package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kulikov/artifact-share/internal/errs"
	"github.com/kulikov/artifact-share/internal/identity"
	"github.com/kulikov/artifact-share/model"
)

const (
	tokenPrefix        = "ash_"
	lastUsedThrottling = time.Minute
)

func mintToken() (plaintext, hash string) {
	plaintext = tokenPrefix + randomSecret()
	return plaintext, hashToken(plaintext)
}

func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

func HashBrowserID(browserID string) string {
	return hashToken(browserID)
}

func (s *Service) isMember(user *model.User) bool {
	local, ok := strings.CutSuffix(user.Email, "@"+s.allowedDomain)
	return ok && local != "" && user.DisabledAt == nil
}

func (s *Service) AuthenticateToken(ctx context.Context, bearer, via string) (*identity.Principal, error) {
	if !strings.HasPrefix(bearer, tokenPrefix) {
		return nil, errs.NewUnauthorizedErrorf("invalid token")
	}

	token, err := s.tokenStore.GetByTokenHash(ctx, hashToken(bearer))
	if err != nil {
		return nil, errs.NewUnauthorizedErrorf("invalid token")
	}

	if token.RevokedAt != nil {
		return nil, errs.NewUnauthorizedErrorf("token is revoked")
	}
	if time.Now().After(token.ExpiresAt) {
		return nil, errs.NewUnauthorizedErrorf("token is expired")
	}

	user, err := s.userStore.GetByID(ctx, token.UserID)
	if err != nil {
		return nil, errs.NewUnauthorizedErrorf("invalid token")
	}
	if !s.isMember(user) {
		return nil, errs.NewUnauthorizedErrorf("user is disabled or not a member")
	}

	if token.LastUsedAt == nil || time.Since(*token.LastUsedAt) > lastUsedThrottling {
		if err := s.tokenStore.UpdateLastUsedAt(ctx, token.ID, time.Now()); err != nil {
			s.log.Warn("failed to update token last_used_at", "token_id", token.ID, "error", err.Error())
		}
	}

	return &identity.Principal{User: user, Via: via, TokenID: &token.ID}, nil
}

func (s *Service) SessionPrincipal(ctx context.Context, email string) (*identity.Principal, error) {
	user, err := s.userStore.GetByEmail(ctx, email)
	if err != nil {
		return nil, errs.NewUnauthorizedErrorf("unknown user")
	}
	if !s.isMember(user) {
		return nil, errs.NewUnauthorizedErrorf("user is disabled or not a member")
	}

	return &identity.Principal{User: user, Via: identity.ViaUI}, nil
}

func (s *Service) UpsertLogin(ctx context.Context, email, name, picture string) error {
	user, err := s.userStore.GetByEmail(ctx, email)
	if isNotFound(err) {
		now := time.Now()
		newUser := &model.User{
			ID:          uuid.Must(uuid.NewV7()).String(),
			Email:       email,
			Name:        name,
			LastLoginAt: &now,
		}
		if picture != "" {
			newUser.Picture = &picture
		}

		if _, err := s.userStore.Create(ctx, newUser); err != nil {
			return err
		}
		s.log.Info("first login, user created", "email", email)
		return nil
	}
	if err != nil {
		return err
	}

	if user.DisabledAt != nil {
		return errs.NewForbiddenErrorf("user is disabled")
	}

	if name != email {
		user.Name = name
	}
	if picture != "" {
		user.Picture = &picture
	}
	now := time.Now()
	user.LastLoginAt = &now

	if _, err := s.userStore.Update(ctx, user); err != nil {
		if isNotFound(err) {
			return errs.NewForbiddenErrorf("user is disabled")
		}
		return err
	}
	return nil
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	general := errs.ToGeneralError(err)
	return general != nil && general.StatusCode() == http.StatusNotFound
}
