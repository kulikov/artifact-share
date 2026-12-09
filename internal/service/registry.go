package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/identity"
)

type Access string

const (
	AccessMember           Access = ""
	AccessGuest            Access = "guest"
	AccessAnonymousOrGuest Access = "anonymous-or-guest"
	AccessMemberOrGuest    Access = "member-or-guest"
)

type OpSpec struct {
	Name        string
	Description string
	Access      Access
	HumanOnly   bool
	MCPHidden   bool
	Mutating    bool
}

type Operation struct {
	Spec    *OpSpec
	Input   *jsonschema.Schema
	handler func(ctx context.Context, oc *OpContext, raw json.RawMessage) (any, error)
}

type RequestMeta struct {
	IP        *string
	UserAgent *string
	RequestID *string
	Origin    string
	GuestID   string
}

type OpContext struct {
	Principal *identity.Principal
	Meta      RequestMeta
}

func register[In any](s *Service, spec *OpSpec, h func(ctx context.Context, oc *OpContext, in In) (any, error)) {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("op %s: input schema: %v", spec.Name, err))
	}

	if _, exists := s.ops[spec.Name]; exists {
		panic(fmt.Sprintf("op %s: duplicate registration", spec.Name))
	}

	s.ops[spec.Name] = &Operation{
		Spec:  spec,
		Input: schema,
		handler: func(ctx context.Context, oc *OpContext, raw json.RawMessage) (any, error) {
			var in In
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, errs.NewBadRequestErrorWithCodef(codeInvalidInput, "invalid arguments for %q: %s", spec.Name, strings.TrimPrefix(err.Error(), "json: "))
				}
			}
			return h(ctx, oc, in)
		},
	}
	s.opOrder = append(s.opOrder, spec.Name)
}

func (s *Service) Operations() []*Operation {
	out := make([]*Operation, 0, len(s.opOrder))
	for _, name := range s.opOrder {
		out = append(out, s.ops[name])
	}
	return out
}

func (s *Service) Execute(ctx context.Context, name string, p *identity.Principal, meta RequestMeta, raw json.RawMessage) (any, error) {
	start := time.Now()
	result, err := s.execute(ctx, name, p, meta, raw)

	attrs := []any{"op", name, "duration_ms", time.Since(start).Milliseconds()}
	if p != nil {
		attrs = append(attrs, "via", p.Via, "member", p.Member())
	}
	if err != nil {
		attrs = append(attrs, "error", err.Error())
	}
	s.log.InfoContext(ctx, "op", attrs...)

	return result, err
}

func (s *Service) execute(ctx context.Context, name string, p *identity.Principal, meta RequestMeta, raw json.RawMessage) (any, error) {
	op, ok := s.ops[name]
	if !ok {
		return nil, errs.NewNotFoundErrorf("unknown operation %q", name)
	}

	if err := s.authorize(ctx, op.Spec, p); err != nil {
		return nil, err
	}

	return op.handler(ctx, &OpContext{Principal: p, Meta: meta}, raw)
}

func (s *Service) authorize(ctx context.Context, spec *OpSpec, p *identity.Principal) error {
	switch spec.Access {
	case AccessGuest:
		if p.Member() {
			return errs.NewNotFoundErrorf("not found")
		}
		if !p.HasBrowser() {
			return errs.NewUnauthorizedErrorf("authentication required")
		}
	case AccessAnonymousOrGuest:
	case AccessMemberOrGuest:
		if !p.Member() && !p.HasBrowser() {
			return errs.NewUnauthorizedErrorf("authentication required")
		}
	default:
		if !p.Member() {
			return s.nonMemberError(ctx, p)
		}
	}

	if spec.HumanOnly && !p.Interactive() {
		return errs.NewForbiddenErrorf("operation %q requires an interactive browser session", spec.Name)
	}

	return nil
}

func (s *Service) nonMemberError(ctx context.Context, p *identity.Principal) error {
	if !p.HasBrowser() {
		return errs.NewUnauthorizedErrorf("authentication required")
	}

	since := time.Now().Add(-guestGrantTTL)
	guest, err := s.shareLinks.HasAnyGrant(ctx, p.BrowserHash, since)
	if err != nil {
		return err
	}
	if !guest {
		if guest, err = s.shareGuests.HasAnyGrant(ctx, p.BrowserHash, since); err != nil {
			return err
		}
	}
	if guest {
		return errs.NewNotFoundErrorf("not found")
	}
	return errs.NewUnauthorizedErrorf("authentication required")
}
