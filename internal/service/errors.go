package service

import (
	"fmt"
	"net/http"

	"github.com/kulikov/artifact-share/internal/errs"
)

const (
	codeInvalidInput         = "invalid-input"
	codeContentTooLarge      = "content-too-large"
	codeVersionConflict      = "version-conflict"
	codeVersionIsCurrent     = "version-is-current"
	codeNotArtifactAuthor    = "not-artifact-author"
	codeEditNotFound         = "edit-not-found"
	codeEditAmbiguous        = "edit-ambiguous"
	codeQuoteNotFound        = "quote-not-found"
	codeQuoteAmbiguous       = "quote-ambiguous"
	codeNotAnnotationAuthor  = "not-annotation-author"
	codeLinkNotFound         = "link-not-found"
	codeLinkUsed             = "link-used"
	codeLinkExpired          = "link-expired"
	codeLinkRevoked          = "link-revoked"
	codeBrowserCookieMissing = "browser-cookie-missing"
	codeMemberSession        = "member-session"
	codeInvalidEmail         = "invalid-email"
	codeMemberEmail          = "member-email"
	codeTooManyRequests      = "too-many-requests"
	codeCodeInvalid          = "code-invalid"
	codeCodeExpired          = "code-expired"
	codeMailFailed           = "mail-failed"
	codeInviteCodeInvalid    = "invite-code-invalid"
	codeDocumentUpdated      = "document-updated"
	codeGuestIdentityChanged = "guest-identity-changed"
	codeGuestAnnotationLimit = "guest-annotation-limit"
	codeGuestThread          = "guest-thread"
)

type DetailedError struct {
	err     error
	Details any
}

func (e *DetailedError) Error() string {
	return e.err.Error()
}

func (e *DetailedError) Unwrap() error {
	return e.err
}

func withDetails(err error, details any) error {
	return &DetailedError{err: err, Details: details}
}

func invalidInput(format string, args ...any) error {
	return errs.NewBadRequestErrorWithCodef(codeInvalidInput, format, args...)
}

func contentTooLarge() error {
	return errs.FromCode(http.StatusRequestEntityTooLarge, fmt.Sprintf("content exceeds %d UTF-8 bytes", maxContentBytes), codeContentTooLarge)
}
