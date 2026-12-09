package errs

import (
	"errors"
	"fmt"
	"net/http"
)

type GeneralError interface {
	error
	Msg() string
	ErrorCode() string
	StatusCode() int
}

type httpError struct {
	cause  error
	msg    string
	code   string
	status int
}

func (e *httpError) Error() string {
	text := http.StatusText(e.status) + ": " + e.msg
	if e.cause != nil {
		return text + ": " + e.cause.Error()
	}
	return text
}

func (e *httpError) Msg() string       { return e.msg }
func (e *httpError) ErrorCode() string { return e.code }
func (e *httpError) StatusCode() int   { return e.status }

func newf(status int, code, format string, args ...any) error {
	return &httpError{msg: fmt.Sprintf(format, args...), code: code, status: status}
}

func FromCode(status int, msg, code string) error {
	return newf(status, code, "%s", msg)
}

func NewBadRequestErrorf(format string, args ...any) error {
	return newf(http.StatusBadRequest, "", format, args...)
}

func NewBadRequestErrorWithCodef(code, format string, args ...any) error {
	return newf(http.StatusBadRequest, code, format, args...)
}

func NewUnauthorizedErrorf(format string, args ...any) error {
	return newf(http.StatusUnauthorized, "", format, args...)
}

func NewForbiddenErrorf(format string, args ...any) error {
	return newf(http.StatusForbidden, "", format, args...)
}

func NewForbiddenErrorWithCodef(code, format string, args ...any) error {
	return newf(http.StatusForbidden, code, format, args...)
}

func NewNotFoundErrorf(format string, args ...any) error {
	return newf(http.StatusNotFound, "", format, args...)
}

func NewNotFoundErrorWithCodef(code, format string, args ...any) error {
	return newf(http.StatusNotFound, code, format, args...)
}

func NewConflictErrorf(format string, args ...any) error {
	return newf(http.StatusConflict, "", format, args...)
}

func NewConflictErrorWithCodef(code, format string, args ...any) error {
	return newf(http.StatusConflict, code, format, args...)
}

func NewTooManyRequestErrorWithCodef(code, format string, args ...any) error {
	return newf(http.StatusTooManyRequests, code, format, args...)
}

func NewServiceUnavailableErrorWithCodef(code, format string, args ...any) error {
	return newf(http.StatusServiceUnavailable, code, format, args...)
}

func WrapInternalServerErrorf(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	return &httpError{cause: err, msg: fmt.Sprintf(format, args...), status: http.StatusInternalServerError}
}

func ToGeneralError(err error) GeneralError {
	var general GeneralError
	if errors.As(err, &general) {
		return general
	}
	return nil
}

func IsNotFoundError(err error) bool {
	general := ToGeneralError(err)
	return general != nil && general.StatusCode() == http.StatusNotFound
}
