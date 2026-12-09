package artifacts

import (
	"context"
	"errors"
	"time"

	"github.com/kulikov/artifact-share/model"
)

type AnnotationMover func(annotations []*model.Annotation, deletedContent, currentContent string)

var (
	ErrVersionConflict  = errors.New("artifacts: base version is not the current version")
	ErrVersionIsCurrent = errors.New("artifacts: the current version cannot be deleted")
)

type Store interface {
	Create(ctx context.Context, artifact *model.Artifact, first *model.ArtifactVersion) (*model.ArtifactVersion, error)
	GetByID(ctx context.Context, id string) (*model.Artifact, error)
	GetVersion(ctx context.Context, artifactID string, version *int) (*model.ArtifactVersionDetail, error)
	ListVersions(ctx context.Context, artifactID string, beforeVersion *int, limit int) ([]*model.ArtifactVersionMeta, error)
	ListRecent(ctx context.Context, userID string, since time.Time) ([]*model.RecentArtifact, error)
	AppendVersion(ctx context.Context, artifactID string, baseVersion int, version *model.ArtifactVersion) (*model.ArtifactVersion, error)
	Delete(ctx context.Context, id, deletedBy string) error
	DeleteVersion(ctx context.Context, artifactID string, version int, deletedBy string, move AnnotationMover) error
	RecordView(ctx context.Context, view *model.ArtifactView) error
	SoftDeleteIdle(ctx context.Context, idleFor time.Duration) (int64, error)
	PurgeDeleted(ctx context.Context, deletedFor time.Duration) (artifacts, versions int64, err error)
}
