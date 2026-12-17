package model

import (
	"errors"
	"fmt"
	"net/http"
)

const (
	CodeInvalidRequest     = "invalid_request"
	CodeInvalidParent      = "invalid_parent"
	CodeInvalidResource    = "invalid_resource"
	CodeUnauthorized       = "unauthorized"
	CodeForbidden          = "forbidden"
	CodeNotFound           = "not_found"
	CodeAlreadyExists      = "already_exists"
	CodeAlreadyClaimed     = "already_claimed"
	CodeBlocked            = "blocked"
	CodeDependencyCycle    = "dependency_cycle"
	CodeDependencyConflict = "dependency_conflict"
	CodeRevisionConflict   = "revision_conflict"
	CodePayloadTooLarge    = "payload_too_large"
	CodeStorageError       = "storage_error"
	CodeTransportError     = "transport_error"
	CodeUnavailable        = "unavailable"
	CodeUnusablePlan       = "unusable_plan"
	CodeUnhealthyBoard     = "unhealthy_board"
)

var (
	ErrInvalidRequest     = &Error{Code: CodeInvalidRequest}
	ErrInvalidParent      = &Error{Code: CodeInvalidParent}
	ErrInvalidResource    = &Error{Code: CodeInvalidResource}
	ErrUnauthorized       = &Error{Code: CodeUnauthorized}
	ErrForbidden          = &Error{Code: CodeForbidden}
	ErrNotFound           = &Error{Code: CodeNotFound}
	ErrAlreadyExists      = &Error{Code: CodeAlreadyExists}
	ErrAlreadyClaimed     = &Error{Code: CodeAlreadyClaimed}
	ErrBlocked            = &Error{Code: CodeBlocked}
	ErrDependencyCycle    = &Error{Code: CodeDependencyCycle}
	ErrDependencyConflict = &Error{Code: CodeDependencyConflict}
	ErrRevisionConflict   = &Error{Code: CodeRevisionConflict}
	ErrPayloadTooLarge    = &Error{Code: CodePayloadTooLarge}
	ErrStorageError       = &Error{Code: CodeStorageError}
	ErrTransportError     = &Error{Code: CodeTransportError}
	ErrUnavailable        = &Error{Code: CodeUnavailable}
	ErrUnusablePlan       = &Error{Code: CodeUnusablePlan}
	ErrUnhealthyBoard     = &Error{Code: CodeUnhealthyBoard}
)

var AllErrorCodes = []string{
	CodeInvalidRequest,
	CodeInvalidParent,
	CodeInvalidResource,
	CodeUnauthorized,
	CodeForbidden,
	CodeNotFound,
	CodeAlreadyExists,
	CodeAlreadyClaimed,
	CodeBlocked,
	CodeDependencyCycle,
	CodeDependencyConflict,
	CodeRevisionConflict,
	CodePayloadTooLarge,
	CodeStorageError,
	CodeTransportError,
	CodeUnavailable,
	CodeUnusablePlan,
	CodeUnhealthyBoard,
}

type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
	Cause   error          `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message == "" {
		return e.Code
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func (e *Error) Is(target error) bool {
	if e == nil || target == nil {
		return false
	}
	other, ok := target.(*Error)
	return ok && other != nil && e.Code != "" && e.Code == other.Code
}

func NewError(code, msg string) *Error {
	return &Error{Code: code, Message: msg}
}

func (e *Error) WithDetails(details map[string]any) *Error {
	if e != nil && len(details) > 0 {
		e.Details = details
	}
	return e
}

func ErrorWithDetails(code, msg string, details map[string]any) *Error {
	return &Error{Code: code, Message: msg, Details: details}
}

func WrapError(code, msg string, cause error) *Error {
	return &Error{Code: code, Message: msg, Cause: cause}
}

func AsError(err error) (*Error, bool) {
	var me *Error
	if errors.As(err, &me) && me != nil {
		return me, true
	}
	return nil, false
}

func HTTPStatus(code string) int {
	switch code {
	case CodeInvalidRequest, CodeInvalidParent, CodeInvalidResource:
		return http.StatusBadRequest
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeForbidden:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeAlreadyExists, CodeAlreadyClaimed, CodeBlocked, CodeDependencyCycle, CodeDependencyConflict:
		return http.StatusConflict
	case CodeRevisionConflict:
		return http.StatusPreconditionFailed
	case CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	me, ok := AsError(err)
	if !ok {
		return 1
	}
	switch me.Code {
	case CodeInvalidRequest, CodeInvalidParent, CodeInvalidResource:
		return 2
	case CodeUnauthorized, CodeForbidden:
		return 3
	case CodeNotFound, CodeAlreadyExists, CodeAlreadyClaimed, CodeBlocked, CodeDependencyCycle, CodeDependencyConflict, CodeRevisionConflict:
		return 4
	default:
		return 1
	}
}
