package sqldb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/pressly/goose/v3"

	"github.com/kulikov/artifact-share/internal/errs"
)

type DB = *sqlx.DB

var (
	ErrNoResults      = errors.New("no results")
	errTooManyResults = errors.New("too many results")
	errInvalidQuery   = errors.New("invalid query")
	errScan           = errors.New("scan failure")
)

func Open(ctx context.Context, dsn string, migrations fs.FS) (DB, error) {
	if strings.Contains(dsn, "://") {
		if _, err := url.Parse(dsn); err != nil {
			return nil, errors.New("DATABASE_URL is not a valid URL: percent-encode special characters in the password")
		}
	}

	db, err := sqlx.ConnectContext(ctx, "postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}

	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(12)
	db.MapperFunc(snakeCase)
	sqlx.NameMapper = snakeCase

	goose.SetBaseFS(migrations)
	goose.SetTableName("schema_history")
	if err := goose.SetDialect("postgres"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrations: %w", err)
	}
	if err := goose.UpContext(ctx, db.DB, "."); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrations: %w", err)
	}

	return db.Unsafe(), nil
}

func ViolateConstraintsError(err error, constraints ...string) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505" && slices.Contains(constraints, pqErr.Constraint)
}

type DBTemplate[T any] struct {
	db  DB
	log *slog.Logger
}

func NewTemplate[T any](db DB, log *slog.Logger) DBTemplate[T] {
	return DBTemplate[T]{db: db, log: log}
}

func (t DBTemplate[T]) Query(ctx context.Context, name, query string, arg any) ([]*T, error) {
	res, err := t.query(ctx, query, arg)
	t.logFailure(ctx, name, err)
	return res, err
}

func (t DBTemplate[T]) QueryOne(ctx context.Context, name, query string, arg any) (*T, error) {
	res, err := t.query(ctx, query, arg)
	switch {
	case err != nil:
	case len(res) == 0:
		return nil, ErrNoResults
	case len(res) > 1:
		err = errTooManyResults
	default:
		return res[0], nil
	}
	t.logFailure(ctx, name, err)
	return nil, err
}

func (t DBTemplate[T]) Exec(ctx context.Context, name, query string, arg any) error {
	bound, args, err := bind(t.db, query, arg)
	if err == nil {
		if _, execErr := t.db.ExecContext(ctx, bound, args...); execErr != nil {
			err = fmt.Errorf("%w: %w", errInvalidQuery, execErr)
		}
	}
	t.logFailure(ctx, name, err)
	return err
}

func (t DBTemplate[T]) query(ctx context.Context, query string, arg any) ([]*T, error) {
	bound, args, err := bind(t.db, query, arg)
	if err != nil {
		return nil, err
	}

	rows, err := t.db.QueryxContext(ctx, bound, args...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidQuery, err)
	}
	defer rows.Close()

	res := make([]*T, 0)
	if err := sqlx.StructScan(rows, &res); err != nil {
		return nil, fmt.Errorf("%w: %w", errScan, err)
	}
	return res, nil
}

func (t DBTemplate[T]) logFailure(ctx context.Context, name string, err error) {
	if err != nil && !errors.Is(err, ErrNoResults) {
		t.log.ErrorContext(ctx, "query failed", "query", name, "error", err.Error())
	}
}

func bind(db DB, query string, arg any) (bound string, params []any, err error) {
	if arg == nil {
		arg = map[string]any{}
	}

	named, params, err := sqlx.Named(query, arg)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errInvalidQuery, err)
	}

	expanded, params, err := sqlx.In(named, params...)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errInvalidQuery, err)
	}

	return db.Rebind(expanded), params, nil
}

func snakeCase(s string) string {
	var b strings.Builder
	for i, r := range s {
		upper := unicode.IsUpper(r)
		if i+1 < len(s) && upper != unicode.IsUpper(rune(s[i+1])) {
			if upper && i > 0 && unicode.IsUpper(rune(s[i-1])) {
				b.WriteRune('_')
			}
			b.WriteRune(unicode.ToLower(r))
			if !upper {
				b.WriteRune('_')
			}
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func WithTx(ctx context.Context, conn DB, fn func(tx *sqlx.Tx) error) error {
	tx, err := conn.BeginTxx(ctx, nil)
	if err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to begin tx")
	}

	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return errs.WrapInternalServerErrorf(rbErr, "failed to rollback tx after error: %s", err)
		}
		return err
	}

	if err := tx.Commit(); err != nil {
		return errs.WrapInternalServerErrorf(err, "failed to commit tx")
	}

	return nil
}
