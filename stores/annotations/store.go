package annotations

import (
	"context"
	"errors"
	"time"

	"github.com/kulikov/artifact-share/model"
)

var (
	ErrNotAuthor      = errors.New("annotations: only the author may delete an annotation or a reply")
	ErrGuestLimit     = errors.New("annotations: guest annotation limit reached")
	ErrVersionChanged = errors.New("annotations: the artifact has a newer version")
)

type Guest struct {
	ID    string
	Email string
}

type Actor struct {
	UserID string
	Guest  *Guest
}

type GuestLimit struct {
	Max    int
	Window time.Duration
}

type Store interface {
	Create(ctx context.Context, annotation *model.Annotation, limit GuestLimit) error
	Get(ctx context.Context, artifactID, id string, viewer *Guest) (*model.AnnotationDetail, error)
	List(ctx context.Context, artifactID, status string, offset, limit int, viewer *Guest) ([]*model.AnnotationDetail, error)
	CountOpen(ctx context.Context, artifactID string) (int, error)
	SetResolved(ctx context.Context, artifactID, id string, resolvedBy *string) error
	Delete(ctx context.Context, artifactID, id string, by Actor) error

	CreateReply(ctx context.Context, artifactID string, reply *model.AnnotationReply, viewer *Guest, limit GuestLimit) error
	ListReplies(ctx context.Context, artifactID string, annotationIDs []string, viewer *Guest) (map[string][]*model.AnnotationReplyDetail, error)
	DeleteReply(ctx context.Context, artifactID, annotationID, id string, by Actor) error

	PurgeDeleted(ctx context.Context, deletedFor time.Duration) (annotations, replies int64, err error)
}
