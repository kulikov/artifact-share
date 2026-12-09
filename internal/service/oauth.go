package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
)

const (
	oauthAccessTTL    = 8 * time.Hour
	oauthRefreshTTL   = 14 * 24 * time.Hour
	oauthCodeTTL      = 60 * time.Second
	refreshReuseGrace = 60 * time.Second
)

var ErrOAuthInvalidGrant = errors.New("oauth: invalid_grant")

type ExchangeInput struct {
	Code         string
	RedirectURI  string
	ClientID     string
	CodeVerifier string
}

type RefreshInput struct {
	RefreshToken string
	ClientID     string
}

type TokenResult struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
	Scope        string
}

func (s *Service) RegisterOAuthClient(ctx context.Context, name string, redirectURIs []string) (*model.OAuthClient, error) {
	client := &model.OAuthClient{
		ID:           uuid.Must(uuid.NewV7()).String(),
		Name:         name,
		RedirectUris: pq.StringArray(redirectURIs),
	}
	return s.oauthClients.Create(ctx, client)
}

func (s *Service) GetOAuthClient(ctx context.Context, id string) (*model.OAuthClient, error) {
	return s.oauthClients.GetByID(ctx, id)
}

func (s *Service) CreateAuthCode(ctx context.Context, clientID, userID, redirectURI, codeChallenge string, scope *string) (string, error) {
	plaintext := randomSecret()

	code := &model.OAuthCode{
		ID:            uuid.Must(uuid.NewV7()).String(),
		CodeHash:      hashToken(plaintext),
		ClientID:      clientID,
		UserID:        userID,
		RedirectUri:   redirectURI,
		CodeChallenge: codeChallenge,
		Scope:         scope,
		ExpiresAt:     time.Now().Add(oauthCodeTTL),
	}

	if _, err := s.oauthCodes.Create(ctx, code); err != nil {
		return "", err
	}

	return plaintext, nil
}

func (s *Service) ExchangeAuthCode(ctx context.Context, in ExchangeInput) (*TokenResult, error) {
	var (
		result   *TokenResult
		replayed *model.OAuthCode
	)

	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		var code model.OAuthCode
		if err := tx.GetContext(ctx, &code, `SELECT * FROM oauth_codes WHERE code_hash = $1 FOR UPDATE;`, hashToken(in.Code)); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrOAuthInvalidGrant
			}
			return err
		}

		if code.ConsumedAt != nil {
			replayed = &code
			return ErrOAuthInvalidGrant
		}
		if time.Now().After(code.ExpiresAt) || code.ClientID != in.ClientID || code.RedirectUri != in.RedirectURI || !verifyPKCE(in.CodeVerifier, code.CodeChallenge) {
			return ErrOAuthInvalidGrant
		}

		if _, err := tx.ExecContext(ctx, `UPDATE oauth_codes SET consumed_at = now() WHERE id = $1;`, code.ID); err != nil {
			return err
		}

		grant := &oauthGrant{
			ClientID:  code.ClientID,
			UserID:    code.UserID,
			Scope:     code.Scope,
			ExpiresAt: time.Now().Add(oauthRefreshTTL),
		}
		issued, err := s.issueTokens(ctx, tx, grant, nil)
		if err != nil {
			return err
		}
		result = issued.result

		_, err = tx.ExecContext(ctx, `
			UPDATE oauth_codes SET access_token_id = $1, refresh_token_id = $2 WHERE id = $3;`,
			issued.accessID, issued.refreshID, code.ID)
		return err
	})
	if replayed != nil {
		s.revokeCodeTokens(ctx, replayed)
	}
	if errors.Is(err, ErrOAuthInvalidGrant) {
		return nil, ErrOAuthInvalidGrant
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to issue oauth tokens")
	}

	return result, nil
}

func (s *Service) RefreshOAuthToken(ctx context.Context, in RefreshInput) (*TokenResult, error) {
	rt, err := s.oauthRefreshTokens.GetByHash(ctx, hashToken(in.RefreshToken))
	if isNotFound(err) {
		return nil, ErrOAuthInvalidGrant
	}
	if err != nil {
		return nil, err
	}

	if rt.ClientID != in.ClientID {
		return nil, ErrOAuthInvalidGrant
	}
	if rt.RevokedAt != nil {
		if time.Since(*rt.RevokedAt) >= refreshReuseGrace {
			s.revokeOAuthFamily(ctx, rt.FamilyID)
		}
		return nil, ErrOAuthInvalidGrant
	}
	if time.Now().After(rt.ExpiresAt) || time.Now().After(rt.GrantExpiresAt) {
		return nil, ErrOAuthInvalidGrant
	}

	user, err := s.userStore.GetByID(ctx, rt.UserID)
	if isNotFound(err) {
		return nil, ErrOAuthInvalidGrant
	}
	if err != nil {
		return nil, err
	}
	if user.DisabledAt != nil {
		return nil, ErrOAuthInvalidGrant
	}

	var result *TokenResult
	err = sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1));`, rt.FamilyID); err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE oauth_refresh_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL;`, rt.ID)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrOAuthInvalidGrant
		}

		grant := &oauthGrant{
			ClientID:  rt.ClientID,
			UserID:    rt.UserID,
			Scope:     rt.Scope,
			FamilyID:  rt.FamilyID,
			ExpiresAt: rt.GrantExpiresAt,
		}
		issued, err := s.issueTokens(ctx, tx, grant, &rt.ID)
		if err != nil {
			return err
		}
		result = issued.result
		return nil
	})
	if errors.Is(err, ErrOAuthInvalidGrant) {
		return nil, ErrOAuthInvalidGrant
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to rotate oauth token")
	}

	return result, nil
}

type oauthGrant struct {
	ClientID  string
	UserID    string
	Scope     *string
	FamilyID  string
	ExpiresAt time.Time
}

type issuedTokens struct {
	accessID  string
	refreshID string
	result    *TokenResult
}

func (s *Service) issueTokens(ctx context.Context, tx *sqlx.Tx, grant *oauthGrant, rotatedFrom *string) (*issuedTokens, error) {
	var clientName string
	if err := tx.GetContext(ctx, &clientName, `SELECT name FROM oauth_clients WHERE id = $1;`, grant.ClientID); err != nil {
		return nil, err
	}

	now := time.Now()
	accessExpires := minTime(now.Add(oauthAccessTTL), grant.ExpiresAt)
	accessID, accessPlaintext, err := insertAgentToken(ctx, tx, grant.UserID, "oauth:"+clientName, accessExpires)
	if err != nil {
		return nil, err
	}

	refreshID := uuid.Must(uuid.NewV7()).String()
	familyID := grant.FamilyID
	if familyID == "" {
		familyID = refreshID
	}
	refreshPlaintext := randomSecret()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO oauth_refresh_tokens (id, client_id, user_id, token_hash, access_token_id, scope, expires_at, rotated_from, family_id, grant_expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);`,
		refreshID, grant.ClientID, grant.UserID, hashToken(refreshPlaintext), accessID, grant.Scope,
		minTime(now.Add(oauthRefreshTTL), grant.ExpiresAt), rotatedFrom, familyID, grant.ExpiresAt); err != nil {
		return nil, err
	}

	return &issuedTokens{
		accessID:  accessID,
		refreshID: refreshID,
		result: &TokenResult{
			AccessToken:  accessPlaintext,
			RefreshToken: refreshPlaintext,
			ExpiresIn:    int(accessExpires.Sub(now).Seconds()),
			Scope:        derefString(grant.Scope),
		},
	}, nil
}

func (s *Service) revokeOAuthFamily(ctx context.Context, familyID string) {
	err := sqldb.WithTx(ctx, s.conn, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1));`, familyID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE agent_tokens SET revoked_at = now()
			WHERE revoked_at IS NULL AND id IN (
				SELECT access_token_id FROM oauth_refresh_tokens WHERE family_id = $1
			);`, familyID); err != nil {
			return err
		}

		_, err := tx.ExecContext(ctx, `
			UPDATE oauth_refresh_tokens SET revoked_at = now()
			WHERE family_id = $1 AND revoked_at IS NULL;`, familyID)
		return err
	})
	if err != nil {
		s.log.Error("failed to revoke oauth token family", "family_id", familyID, "error", err.Error())
	}
}

func (s *Service) revokeCodeTokens(ctx context.Context, code *model.OAuthCode) {
	now := time.Now()

	if code.AccessTokenID != nil {
		if err := s.tokenStore.Revoke(ctx, *code.AccessTokenID, now); err != nil {
			s.log.Error("failed to revoke replayed code access token", "code_id", code.ID, "error", err.Error())
		}
	}
	if code.RefreshTokenID == nil {
		return
	}

	var familyID string
	if err := s.conn.GetContext(ctx, &familyID, `SELECT family_id FROM oauth_refresh_tokens WHERE id = $1;`, *code.RefreshTokenID); err != nil {
		s.log.Error("failed to find replayed code token family", "code_id", code.ID, "error", err.Error())
		return
	}
	s.revokeOAuthFamily(ctx, familyID)
}

func insertAgentToken(ctx context.Context, tx *sqlx.Tx, userID, name string, expiresAt time.Time) (id, plaintext string, err error) {
	id = uuid.Must(uuid.NewV7()).String()
	plaintext, hash := mintToken()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO agent_tokens (id, user_id, name, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5);`, id, userID, name, hash, expiresAt)
	return id, plaintext, err
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func verifyPKCE(verifier, challenge string) bool {
	if verifier == "" || challenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
