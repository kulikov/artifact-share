package identity

import (
	"context"

	"github.com/kulikov/artifact-share/model"
)

const (
	ViaUI  = "ui"
	ViaMCP = "mcp"
)

type Principal struct {
	User        *model.User
	BrowserHash string
	Via         string
	TokenID     *string
}

func (p *Principal) Member() bool {
	return p != nil && p.User != nil
}

func (p *Principal) HasBrowser() bool {
	return p != nil && p.BrowserHash != ""
}

func (p *Principal) Interactive() bool {
	return p != nil && p.Via == ViaUI
}

type contextKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(contextKey{}).(*Principal)
	return p, ok
}
