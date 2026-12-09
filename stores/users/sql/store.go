package sql //revive:disable:var-naming

import (
	"context"
	"errors"
	"log/slog"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/sqldb"
	"github.com/kulikov/artifact-share/model"
	"github.com/kulikov/artifact-share/stores/users"
)

type UserStore struct {
	db sqldb.DBTemplate[model.User]
}

var _ users.Store = (*UserStore)(nil)

func NewUserStore(conn sqldb.DB, log *slog.Logger) *UserStore {
	return &UserStore{
		db: sqldb.NewTemplate[model.User](conn, log),
	}
}

func (s *UserStore) Create(ctx context.Context, user *model.User) (*model.User, error) {
	res, err := s.db.QueryOne(ctx, "UserStore.Create", `
		INSERT INTO users (id, email, name, picture, last_login_at, disabled_at)
		VALUES (:id, :email, :name, :picture, :last_login_at, :disabled_at)
		RETURNING *;`, user)
	if err != nil && sqldb.ViolateConstraintsError(err, "users_email_uniq") {
		return nil, errs.NewConflictErrorf("user with this email already exists")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to insert user")
	}

	return res, nil
}

func (s *UserStore) GetByID(ctx context.Context, id string) (*model.User, error) {
	res, err := s.db.QueryOne(ctx, "UserStore.GetByID", `
		SELECT * FROM users WHERE id = :id;`, map[string]any{"id": id})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("user not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get user")
	}

	return res, nil
}

func (s *UserStore) GetByEmail(ctx context.Context, email string) (*model.User, error) {
	res, err := s.db.QueryOne(ctx, "UserStore.GetByEmail", `
		SELECT * FROM users WHERE email = :email;`, map[string]any{"email": email})
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("user not found")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to get user")
	}

	return res, nil
}

func (s *UserStore) Update(ctx context.Context, user *model.User) (*model.User, error) {
	res, err := s.db.QueryOne(ctx, "UserStore.Update", `
		UPDATE users
		SET name = :name, picture = :picture, last_login_at = :last_login_at
		WHERE id = :id AND disabled_at IS NULL
		RETURNING *;`, user)
	if err != nil && errors.Is(err, sqldb.ErrNoResults) {
		return nil, errs.NewNotFoundErrorf("user not found or disabled")
	}
	if err != nil {
		return nil, errs.WrapInternalServerErrorf(err, "failed to update user")
	}

	return res, nil
}
