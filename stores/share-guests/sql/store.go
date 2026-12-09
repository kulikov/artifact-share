package sql //revive:disable:var-naming

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	shareguests "github.com/kulikov/artifact-share/stores/share-guests"
)

type ShareGuestStore struct {
	conn     sqldb.DB
	guests   sqldb.DBTemplate[model.ShareGuest]
	details  sqldb.DBTemplate[model.ShareGuestDetail]
	browsers sqldb.DBTemplate[model.ShareGuestBrowser]
}

var _ shareguests.Store = (*ShareGuestStore)(nil)

func NewShareGuestStore(conn sqldb.DB, log *slog.Logger) *ShareGuestStore {
	return &ShareGuestStore{
		conn:     conn,
		guests:   sqldb.NewTemplate[model.ShareGuest](conn, log),
		details:  sqldb.NewTemplate[model.ShareGuestDetail](conn, log),
		browsers: sqldb.NewTemplate[model.ShareGuestBrowser](conn, log),
	}
}

func (s *ShareGuestStore) IssueCode(ctx context.Context, code *model.ShareGuestCode, limits shareguests.Limits) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, code.ArtifactID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('artifact-share-guest-codes'));`); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock guest code issuance")
		}

		if err := checkLimits(ctx, tx, code.Email, code.IP, code.ArtifactID, limits); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE share_guest_codes SET consumed_at = now()
			WHERE artifact_id = $1 AND email = $2 AND browser_hash = $3 AND consumed_at IS NULL;`,
			code.ArtifactID, code.Email, code.BrowserHash); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to supersede guest codes")
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO share_guest_codes (id, artifact_id, email, browser_hash, source_link_id, code_hash, expires_at, ip)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8);`,
			code.ID, code.ArtifactID, code.Email, code.BrowserHash, code.SourceLinkID, code.CodeHash, code.ExpiresAt, code.IP); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to insert guest code")
		}

		return nil
	})
}

func (s *ShareGuestStore) CheckLimits(ctx context.Context, email string, ip *string, limits shareguests.Limits) error {
	return checkLimits(ctx, s.conn, email, ip, "", limits)
}

func checkLimits(ctx context.Context, q sqlx.QueryerContext, email string, ip *string, artifactID string, limits shareguests.Limits) error {
	var emailMinute, emailDay, ipDay, artifactDay, totalDay int
	if err := q.QueryRowxContext(ctx, `
		SELECT
			(SELECT count(*) FROM share_guest_codes WHERE email = $1 AND created_at > now() - interval '1 minute'),
			(SELECT count(*) FROM share_guest_codes WHERE email = $1 AND created_at > now() - interval '1 day'),
			(SELECT count(*) FROM share_guest_codes WHERE ip = $2 AND created_at > now() - interval '1 day'),
			(SELECT count(*) FROM share_guest_codes WHERE artifact_id = $3 AND created_at > now() - interval '1 day'),
			(SELECT count(*) FROM share_guest_codes WHERE created_at > now() - interval '1 day');`,
		email, ip, artifactID).Scan(&emailMinute, &emailDay, &ipDay, &artifactDay, &totalDay); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to count guest code requests")
	}

	if emailMinute >= limits.EmailPerMinute || emailDay >= limits.EmailPerDay || ipDay >= limits.IPPerDay ||
		artifactDay >= limits.ArtifactPerDay || totalDay >= limits.TotalPerDay {
		return shareguests.ErrTooManyRequests
	}
	return nil
}

func (s *ShareGuestStore) DeleteCode(ctx context.Context, id string) error {
	if _, err := s.conn.ExecContext(ctx, `DELETE FROM share_guest_codes WHERE id = $1;`, id); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to delete guest code")
	}
	return nil
}

func (s *ShareGuestStore) Verify(ctx context.Context, p *shareguests.VerifyParams) (*shareguests.VerifyOutcome, error) {
	outcome := &shareguests.VerifyOutcome{}

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		var artifactID string
		err := tx.GetContext(ctx, &artifactID, `
			SELECT artifact_id FROM share_guest_codes WHERE id = $1 AND browser_hash = $2;`, p.CodeID, p.BrowserHash)
		if errors.Is(err, sql.ErrNoRows) {
			outcome.Result = shareguests.VerifyUnknown
			return nil
		}
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to find guest code")
		}

		found, err := lockArtifact(ctx, tx, artifactID)
		if err != nil {
			return err
		}
		if !found {
			outcome.Result = shareguests.VerifyDead
			return nil
		}

		var code model.ShareGuestCode
		if err := tx.GetContext(ctx, &code, `SELECT * FROM share_guest_codes WHERE id = $1 FOR UPDATE;`, p.CodeID); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock guest code")
		}
		if code.ConsumedAt != nil || !time.Now().Before(code.ExpiresAt) || code.Attempts >= p.MaxAttempts {
			outcome.Result = shareguests.VerifyDead
			return nil
		}

		matches := subtle.ConstantTimeCompare([]byte(code.CodeHash), []byte(p.CodeHash)) == 1
		if _, err := tx.ExecContext(ctx, `
			UPDATE share_guest_codes
			SET attempts = attempts + 1, consumed_at = CASE WHEN $2 THEN now() END
			WHERE id = $1;`, code.ID, matches); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to count guest code attempt")
		}
		if !matches {
			outcome.Result = shareguests.VerifyWrong
			return nil
		}

		guest, err := enterGuest(ctx, tx, &code, p)
		if err != nil {
			return err
		}
		if guest == nil {
			outcome.Result = shareguests.VerifyMuted
			return nil
		}

		if err := bindGuestBrowser(ctx, tx, guest.ID, p.BrowserHash, p.IP, p.UserAgent); err != nil {
			return err
		}

		if guest.ApprovedAt != nil {
			if _, err := tx.ExecContext(ctx, `
				UPDATE share_guests SET invite_code_hash = NULL
				WHERE id = $1 AND invite_code_hash IS NOT NULL AND invite_redeemed_at IS NULL;`, guest.ID); err != nil {
				return errs.WrapInternalServerErrorf(err, "failed to consume guest invite")
			}
		}

		outcome.Result = shareguests.VerifyEntered
		outcome.Guest = guest
		return nil
	})
	if err != nil {
		return nil, err
	}

	return outcome, nil
}

func enterGuest(ctx context.Context, tx *sqlx.Tx, code *model.ShareGuestCode, p *shareguests.VerifyParams) (*model.ShareGuest, error) {
	var guest model.ShareGuest

	err := tx.GetContext(ctx, &guest, `
		SELECT * FROM share_guests
		WHERE artifact_id = $1 AND email = $2 AND denied_at IS NULL AND revoked_at IS NULL
		FOR UPDATE;`, code.ArtifactID, code.Email)
	if errors.Is(err, sql.ErrNoRows) {
		var denied bool
		if err := tx.GetContext(ctx, &denied, `
			SELECT EXISTS (
				SELECT 1 FROM share_guests
				WHERE artifact_id = $1 AND email = $2 AND denied_at > now() - make_interval(secs => $3));`,
			code.ArtifactID, code.Email, p.DenialQuiet.Seconds()); err != nil {
			return nil, errs.WrapInternalServerErrorf(err, "failed to check guest denials")
		}
		if denied {
			return nil, nil
		}

		if err := tx.GetContext(ctx, &guest, `
			INSERT INTO share_guests (id, artifact_id, email, source_link_id, requested_at, requested_ip, requested_user_agent)
			VALUES ($1, $2, $3, $4, now(), $5, $6)
			ON CONFLICT DO NOTHING
			RETURNING *;`, p.NewGuestID, code.ArtifactID, code.Email, code.SourceLinkID, p.IP, p.UserAgent); err != nil {
			return nil, errs.WrapInternalServerErrorf(err, "failed to insert guest request")
		}
		return &guest, nil
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to lock guest")
	}

	err = tx.GetContext(ctx, &guest, `
		UPDATE share_guests
		SET requested_at = now(), requested_ip = $2, requested_user_agent = $3,
		    source_link_id = COALESCE($4, source_link_id), notified_at = NULL
		WHERE id = $1
		  AND approved_at IS NULL
		  AND requested_at < now() - make_interval(secs => $5)
		RETURNING *;`, guest.ID, p.IP, p.UserAgent, code.SourceLinkID, p.RequestTTL.Seconds())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, errs.WrapInternalServerErrorf(err, "failed to reopen guest request")
	}

	return &guest, nil
}

func (s *ShareGuestStore) ClaimRequestMail(ctx context.Context, p *shareguests.RequestMailParams) (*model.ShareGuestRequestMail, error) {
	var mail model.ShareGuestRequestMail
	claimed := false

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('artifact-share-guest-request-mail'));`); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock guest request mail")
		}

		err := tx.GetContext(ctx, &mail, `
			WITH target AS (
				SELECT g.id, g.artifact_id, g.email, COALESCE(
					(SELECT u.email FROM share_links l JOIN users u ON u.id = l.created_by AND u.disabled_at IS NULL
					 WHERE l.id = g.source_link_id),
					(SELECT u.email FROM users u WHERE u.id = a.created_by AND u.disabled_at IS NULL)) AS to_email
				FROM share_guests g
				JOIN artifacts a ON a.id = g.artifact_id AND a.deleted_at IS NULL
				WHERE g.id = $1
				  AND (
					SELECT count(*) FROM share_guests n
					WHERE n.artifact_id = g.artifact_id AND n.notified_at > now() - interval '1 day') < $3
			)
			UPDATE share_guests g SET notified_at = now()
			FROM target t
			WHERE g.id = t.id
			  AND t.to_email IS NOT NULL
			  AND g.notified_at IS NULL
			  AND g.approved_at IS NULL AND g.denied_at IS NULL AND g.revoked_at IS NULL
			  AND g.requested_at > now() - make_interval(secs => $2)
			RETURNING t.artifact_id, t.email AS guest_email, t.to_email;`,
			p.GuestID, p.RequestTTL.Seconds(), p.MailsPerDayCap)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to claim guest request mail")
		}

		claimed = true
		return nil
	})
	if err != nil || !claimed {
		return nil, err
	}

	return &mail, nil
}

func (s *ShareGuestStore) ReleaseRequestMail(ctx context.Context, guestID string) error {
	if _, err := s.conn.ExecContext(ctx, `UPDATE share_guests SET notified_at = NULL WHERE id = $1;`, guestID); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to release guest request mail")
	}
	return nil
}

func (s *ShareGuestStore) Approve(ctx context.Context, artifactID, guestID, by string, requestTTL time.Duration) (*model.ShareGuest, error) {
	var guest model.ShareGuest

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, artifactID); err != nil {
			return err
		}

		return getOne(tx.GetContext(ctx, &guest, `
			UPDATE share_guests SET approved_at = now(), approved_by = $3
			WHERE id = $1 AND artifact_id = $2
			  AND approved_at IS NULL AND denied_at IS NULL AND revoked_at IS NULL
			  AND requested_at > now() - make_interval(secs => $4)
			RETURNING *;`, guestID, artifactID, by, requestTTL.Seconds()), "failed to approve guest")
	})
	if err != nil {
		return nil, err
	}

	return &guest, nil
}

func (s *ShareGuestStore) Invite(ctx context.Context, invite *model.ShareGuest) (*model.ShareGuest, string, error) {
	var (
		guest model.ShareGuest
		kind  string
	)

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, invite.ArtifactID); err != nil {
			return err
		}

		err := tx.GetContext(ctx, &guest, `
			INSERT INTO share_guests (id, artifact_id, email, invited_by, approved_at, approved_by)
			VALUES ($1, $2, $3, $4, now(), $4)
			ON CONFLICT DO NOTHING
			RETURNING *;`, invite.ID, invite.ArtifactID, invite.Email, *invite.InvitedBy)
		if err == nil {
			kind = shareguests.InviteCreated
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return errs.WrapInternalServerErrorf(err, "failed to insert guest invite")
		}

		err = tx.GetContext(ctx, &guest, `
			UPDATE share_guests SET approved_at = now(), approved_by = $3
			WHERE artifact_id = $1 AND email = $2
			  AND approved_at IS NULL AND denied_at IS NULL AND revoked_at IS NULL
			RETURNING *;`, invite.ArtifactID, invite.Email, *invite.InvitedBy)
		if err == nil {
			kind = shareguests.InviteApproved
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return errs.WrapInternalServerErrorf(err, "failed to approve guest by invite")
		}

		kind = shareguests.InviteNone
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if kind == shareguests.InviteNone {
		return nil, kind, nil
	}

	return &guest, kind, nil
}

func (s *ShareGuestStore) Deny(ctx context.Context, artifactID, guestID, by string) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, artifactID); err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE share_guests SET denied_at = now(), denied_by = $3
			WHERE id = $1 AND artifact_id = $2
			  AND approved_at IS NULL AND denied_at IS NULL AND revoked_at IS NULL;`, guestID, artifactID, by)
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to deny guest")
		}

		affected, err := res.RowsAffected()
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to count denied guests")
		}
		if affected == 0 {
			return errs.NewNotFoundErrorf("guest not found")
		}
		return nil
	})
}

func (s *ShareGuestStore) Revoke(ctx context.Context, artifactID, guestID, by string) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, artifactID); err != nil {
			return err
		}

		var email string
		if err := getOne(tx.GetContext(ctx, &email, `
			UPDATE share_guests SET revoked_at = now(), revoked_by = $3
			WHERE id = $1 AND artifact_id = $2
			  AND approved_at IS NOT NULL AND denied_at IS NULL AND revoked_at IS NULL
			RETURNING email;`, guestID, artifactID, by), "failed to revoke guest"); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE share_guest_codes SET consumed_at = now()
			WHERE artifact_id = $1 AND email = $2 AND consumed_at IS NULL;`, artifactID, email); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to consume the guest's codes")
		}

		return nil
	})
}

func (s *ShareGuestStore) RevokeAll(ctx context.Context, artifactID, by string) error {
	return sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, artifactID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE share_links SET revoked_at = now() WHERE artifact_id = $1 AND revoked_at IS NULL;`, artifactID); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to revoke the artifact's links")
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE share_guests SET revoked_at = now(), revoked_by = $2
			WHERE artifact_id = $1 AND denied_at IS NULL AND revoked_at IS NULL;`, artifactID, by); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to revoke the artifact's guests")
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE share_guest_codes SET consumed_at = now() WHERE artifact_id = $1 AND consumed_at IS NULL;`, artifactID); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to consume the artifact's guest codes")
		}

		return nil
	})
}

func (s *ShareGuestStore) ResendTarget(ctx context.Context, artifactID, guestID string) (*model.ShareGuest, error) {
	var guest model.ShareGuest

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, artifactID); err != nil {
			return err
		}

		return getOne(tx.GetContext(ctx, &guest, `
			SELECT * FROM share_guests
			WHERE id = $1 AND artifact_id = $2
			  AND approved_at IS NOT NULL AND denied_at IS NULL AND revoked_at IS NULL
			  AND access_mailed_at IS NULL
			FOR UPDATE;`, guestID, artifactID), "failed to read guest")
	})
	if err != nil {
		return nil, err
	}

	return &guest, nil
}

func (s *ShareGuestStore) MarkAccessMailed(ctx context.Context, guestID string) error {
	if _, err := s.conn.ExecContext(ctx, `
		UPDATE share_guests SET access_mailed_at = now() WHERE id = $1 AND revoked_at IS NULL;`, guestID); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to mark guest access mailed")
	}
	return nil
}

func (s *ShareGuestStore) SetInviteCode(ctx context.Context, p *shareguests.InviteCodeParams) (bool, error) {
	var minted bool

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if err := requireArtifact(ctx, tx, p.ArtifactID); err != nil {
			return err
		}

		var redeemedAt *time.Time
		if err := getOne(tx.GetContext(ctx, &redeemedAt, `
			SELECT invite_redeemed_at FROM share_guests
			WHERE id = $1 AND artifact_id = $2
			  AND approved_at IS NOT NULL AND denied_at IS NULL AND revoked_at IS NULL
			FOR UPDATE;`, p.GuestID, p.ArtifactID), "failed to lock guest invite"); err != nil {
			return err
		}
		if redeemedAt != nil {
			return nil
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE share_guests SET invite_code_hash = $2, invite_expires_at = now() + make_interval(secs => $3)
			WHERE id = $1;`, p.GuestID, p.CodeHash, p.TTL.Seconds()); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to set guest invite code")
		}

		minted = true
		return nil
	})
	if err != nil {
		return false, err
	}

	return minted, nil
}

func (s *ShareGuestStore) RedeemInvite(ctx context.Context, p *shareguests.RedeemInviteParams) (*model.ShareGuest, error) {
	var redeemed *model.ShareGuest

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		found, err := lockArtifact(ctx, tx, p.ArtifactID)
		if err != nil {
			return err
		}
		if !found {
			return nil
		}

		var candidates []model.ShareGuest
		if err := tx.SelectContext(ctx, &candidates, `
			SELECT * FROM share_guests
			WHERE artifact_id = $1 AND invite_code_hash IS NOT NULL
			  AND approved_at IS NOT NULL AND denied_at IS NULL AND revoked_at IS NULL
			FOR UPDATE;`, p.ArtifactID); err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to lock guest invites")
		}

		var guest *model.ShareGuest
		for i := range candidates {
			if subtle.ConstantTimeCompare([]byte(*candidates[i].InviteCodeHash), []byte(p.CodeHash(candidates[i].ID))) == 1 {
				guest = &candidates[i]
				break
			}
		}
		if guest == nil {
			return nil
		}

		if guest.InviteRedeemedAt != nil {
			if guest.InviteRedeemedBrowserHash == nil || *guest.InviteRedeemedBrowserHash != p.BrowserHash {
				return nil
			}

			var fresh bool
			if err := tx.GetContext(ctx, &fresh, `
				SELECT invite_redeemed_at > now() - make_interval(secs => $2) FROM share_guests WHERE id = $1;`,
				guest.ID, p.GrantTTL.Seconds()); err != nil {
				return errs.WrapInternalServerErrorf(err, "failed to check guest invite redemption")
			}
			if fresh {
				redeemed = guest
			}
			return nil
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE share_guests SET invite_redeemed_at = now(), invite_redeemed_browser_hash = $2
			WHERE id = $1 AND invite_expires_at > now();`, guest.ID, p.BrowserHash)
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to redeem guest invite")
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return errs.WrapInternalServerErrorf(err, "failed to count redeemed guest invites")
		}
		if affected == 0 {
			return nil
		}

		if err := bindGuestBrowser(ctx, tx, guest.ID, p.BrowserHash, p.IP, p.UserAgent); err != nil {
			return err
		}

		redeemed = guest
		return nil
	})
	if err != nil {
		return nil, err
	}

	return redeemed, nil
}

func (s *ShareGuestStore) List(ctx context.Context, artifactID string) ([]*model.ShareGuestDetail, []*model.ShareGuestBrowser, error) {
	guests, err := s.details.Query(ctx, "ShareGuestStore.List", `
		SELECT g.*,
		       iu.email AS invited_by_email, iu.name AS invited_by_name,
		       au.email AS approved_by_email, au.name AS approved_by_name,
		       l.created_at AS source_link_created_at, l.redeemed_at AS source_link_redeemed_at,
		       lu.email AS source_link_by_email, lu.name AS source_link_by_name
		FROM share_guests g
		JOIN artifacts a ON a.id = g.artifact_id AND a.deleted_at IS NULL
		LEFT JOIN users iu ON iu.id = g.invited_by
		LEFT JOIN users au ON au.id = g.approved_by
		LEFT JOIN share_links l ON l.id = g.source_link_id
		LEFT JOIN users lu ON lu.id = l.created_by
		WHERE g.artifact_id = :artifact_id AND g.denied_at IS NULL AND g.revoked_at IS NULL
		ORDER BY g.created_at DESC;`, map[string]any{"artifact_id": artifactID})
	if err != nil {
		return nil, nil, errs.WrapInternalServerErrorf(err, "failed to list share guests")
	}

	browsers, err := s.browsers.Query(ctx, "ShareGuestStore.ListBrowsers", `
		SELECT b.* FROM share_guest_browsers b
		JOIN share_guests g ON g.id = b.guest_id AND g.denied_at IS NULL AND g.revoked_at IS NULL
		JOIN artifacts a ON a.id = g.artifact_id AND a.deleted_at IS NULL
		WHERE g.artifact_id = :artifact_id
		ORDER BY b.verified_at DESC;`, map[string]any{"artifact_id": artifactID})
	if err != nil {
		return nil, nil, errs.WrapInternalServerErrorf(err, "failed to list share guest browsers")
	}

	return guests, browsers, nil
}

func (s *ShareGuestStore) FindGrant(ctx context.Context, browserHash, artifactID string, verifiedSince time.Time) (*model.ShareGuest, error) {
	res, err := s.guests.QueryOne(ctx, "ShareGuestStore.FindGrant", `
		SELECT g.* FROM share_guest_browsers b
		JOIN share_guests g ON g.id = b.guest_id
		JOIN artifacts a ON a.id = g.artifact_id AND a.deleted_at IS NULL
		WHERE b.browser_hash = :browser_hash
		  AND g.artifact_id = :artifact_id
		  AND g.approved_at IS NOT NULL
		  AND g.denied_at IS NULL
		  AND g.revoked_at IS NULL
		  AND b.verified_at > :since
		ORDER BY b.verified_at DESC
		LIMIT 1;`, map[string]any{"browser_hash": browserHash, "artifact_id": artifactID, "since": verifiedSince})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to check guest grant")
	}

	return res, nil
}

func (s *ShareGuestStore) LatestBinding(ctx context.Context, browserHash, artifactID string, verifiedSince time.Time) (*model.ShareGuest, error) {
	res, err := s.guests.QueryOne(ctx, "ShareGuestStore.LatestBinding", `
		SELECT g.* FROM share_guest_browsers b
		JOIN share_guests g ON g.id = b.guest_id
		JOIN artifacts a ON a.id = g.artifact_id AND a.deleted_at IS NULL
		WHERE b.browser_hash = :browser_hash
		  AND g.artifact_id = :artifact_id
		  AND b.verified_at > :since
		ORDER BY b.verified_at DESC
		LIMIT 1;`, map[string]any{"browser_hash": browserHash, "artifact_id": artifactID, "since": verifiedSince})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, nil
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to find the browser's latest guest binding")
	}

	return res, nil
}

func (s *ShareGuestStore) HasAnyGrant(ctx context.Context, browserHash string, verifiedSince time.Time) (bool, error) {
	res, err := s.guests.Query(ctx, "ShareGuestStore.HasAnyGrant", `
		SELECT g.* FROM share_guest_browsers b
		JOIN share_guests g ON g.id = b.guest_id
		JOIN artifacts a ON a.id = g.artifact_id AND a.deleted_at IS NULL
		WHERE b.browser_hash = :browser_hash
		  AND g.approved_at IS NOT NULL
		  AND g.denied_at IS NULL
		  AND g.revoked_at IS NULL
		  AND b.verified_at > :since
		LIMIT 1;`, map[string]any{"browser_hash": browserHash, "since": verifiedSince})
	if err != nil {
		return false, errs.WrapInternalServerErrorf(err, "failed to check guest grants")
	}

	return len(res) > 0, nil
}

func (s *ShareGuestStore) Purge(ctx context.Context, codesOlderThan, guestsOlderThan time.Duration) (codes, guests int64, err error) {
	res, err := s.conn.ExecContext(ctx, `
		DELETE FROM share_guest_codes WHERE created_at < now() - make_interval(secs => $1);`, codesOlderThan.Seconds())
	if err != nil {
		return 0, 0, errs.WrapInternalServerErrorf(err, "failed to purge guest codes")
	}
	if codes, err = res.RowsAffected(); err != nil {
		return 0, 0, errs.WrapInternalServerErrorf(err, "failed to count purged guest codes")
	}

	res, err = s.conn.ExecContext(ctx, `
		DELETE FROM share_guests g
		WHERE g.approved_at IS NULL
		  AND COALESCE(g.denied_at, g.revoked_at, g.requested_at) < now() - make_interval(secs => $1)
		  AND NOT EXISTS (
		      SELECT 1 FROM artifact_annotations n WHERE n.created_by_guest_id = g.id OR n.deleted_by_guest_id = g.id)
		  AND NOT EXISTS (
		      SELECT 1 FROM artifact_annotation_replies r WHERE r.created_by_guest_id = g.id OR r.deleted_by_guest_id = g.id);`, guestsOlderThan.Seconds())
	if err != nil {
		return codes, 0, errs.WrapInternalServerErrorf(err, "failed to purge closed guests")
	}
	if guests, err = res.RowsAffected(); err != nil {
		return codes, 0, errs.WrapInternalServerErrorf(err, "failed to count purged guests")
	}

	return codes, guests, nil
}

func bindGuestBrowser(ctx context.Context, tx *sqlx.Tx, guestID, browserHash string, ip, userAgent *string) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO share_guest_browsers (guest_id, browser_hash, verified_at, ip, user_agent)
		VALUES ($1, $2, now(), $3, $4)
		ON CONFLICT (guest_id, browser_hash) DO UPDATE
		SET verified_at = now(), ip = EXCLUDED.ip, user_agent = EXCLUDED.user_agent;`,
		guestID, browserHash, ip, userAgent); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to bind guest browser")
	}
	return nil
}

func lockArtifact(ctx context.Context, tx *sqlx.Tx, id string) (bool, error) {
	var locked string
	err := tx.GetContext(ctx, &locked, `SELECT id FROM artifacts WHERE id = $1 AND deleted_at IS NULL FOR UPDATE;`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, errs.WrapInternalServerErrorf(err, "failed to lock artifact")
	}
	return true, nil
}

func requireArtifact(ctx context.Context, tx *sqlx.Tx, id string) error {
	found, err := lockArtifact(ctx, tx, id)
	if err != nil {
		return err
	}
	if !found {
		return errs.NewNotFoundErrorf("artifact not found")
	}
	return nil
}

func getOne(err error, failure string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFoundErrorf("guest not found")
	}
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "%s", failure)
	}
	return nil
}
