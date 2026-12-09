package maintenance

import (
	"context"
	"log/slog"
	"time"

	"github.com/kulikov/artifact-share/internal/config"
	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/stores/annotations"
	"github.com/kulikov/artifact-share/stores/artifacts"
	oauthclients "github.com/kulikov/artifact-share/stores/oauth-clients"
	shareguests "github.com/kulikov/artifact-share/stores/share-guests"
)

const (
	lockKey             int64 = 0x62726f6e5f6d6e74
	unusedClientTTL           = 24 * time.Hour
	guestCodePurgeAge         = 24 * time.Hour
	closedGuestPurgeAge       = 30 * 24 * time.Hour
)

type Job struct {
	conn         sqldb.DB
	artifacts    artifacts.Store
	annotations  annotations.Store
	oauthClients oauthclients.Store
	shareGuests  shareguests.Store
	cfg          config.MaintenanceConfig
	log          *slog.Logger
}

func New(conn sqldb.DB, artifactStore artifacts.Store, annotationStore annotations.Store, clientStore oauthclients.Store, guestStore shareguests.Store, cfg config.MaintenanceConfig, log *slog.Logger) *Job {
	return &Job{conn: conn, artifacts: artifactStore, annotations: annotationStore, oauthClients: clientStore, shareGuests: guestStore, cfg: cfg, log: log}
}

func (j *Job) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(j.cfg.Interval)
		defer ticker.Stop()

		for {
			if _, err := j.Run(ctx); err != nil {
				j.log.ErrorContext(ctx, "maintenance run failed", "error", err.Error())
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (j *Job) Run(ctx context.Context) (bool, error) {
	conn, err := j.conn.Connx(ctx)
	if err != nil {
		return false, errs.WrapInternalServerErrorf(err, "failed to get a maintenance connection")
	}
	defer conn.Close()

	var locked bool
	if err := conn.GetContext(ctx, &locked, `SELECT pg_try_advisory_lock($1);`, lockKey); err != nil {
		return false, errs.WrapInternalServerErrorf(err, "failed to take the maintenance lock")
	}
	if !locked {
		j.log.InfoContext(ctx, "maintenance skipped, another instance holds the lock")
		return false, nil
	}
	defer func() {
		if _, err := conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1);`, lockKey); err != nil {
			j.log.ErrorContext(ctx, "maintenance unlock failed", "error", err.Error())
		}
	}()

	if j.cfg.Retention > 0 {
		idle, err := j.artifacts.SoftDeleteIdle(ctx, j.cfg.Retention)
		if err != nil {
			return true, err
		}
		j.log.InfoContext(ctx, "maintenance retention done", "soft_deleted_artifacts", idle, "idle_for", j.cfg.Retention.String())
	}

	purgedArtifacts, purgedVersions, err := j.artifacts.PurgeDeleted(ctx, j.cfg.PurgeAfter)
	if err != nil {
		return true, err
	}
	j.log.InfoContext(ctx, "maintenance purge done", "purged_artifacts", purgedArtifacts, "purged_versions", purgedVersions, "deleted_for", j.cfg.PurgeAfter.String())

	purgedAnnotations, purgedReplies, err := j.annotations.PurgeDeleted(ctx, j.cfg.PurgeAfter)
	if err != nil {
		return true, err
	}
	j.log.InfoContext(ctx, "maintenance annotation purge done", "purged_annotations", purgedAnnotations, "purged_replies", purgedReplies)

	clients, err := j.oauthClients.DeleteUnused(ctx, unusedClientTTL)
	if err != nil {
		return true, err
	}
	j.log.InfoContext(ctx, "maintenance oauth client cleanup done", "deleted_clients", clients)

	codes, guests, err := j.shareGuests.Purge(ctx, guestCodePurgeAge, closedGuestPurgeAge)
	if err != nil {
		return true, err
	}
	j.log.InfoContext(ctx, "maintenance guest purge done", "purged_codes", codes, "purged_guests", guests)

	return true, nil
}
