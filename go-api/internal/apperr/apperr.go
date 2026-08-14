// Package apperr defines the single error type that crosses this service's
// layer boundaries.
//
// Why a dedicated error type instead of returning raw `error` values?
//
// The HTTP layer needs two things the domain cannot express with a bare error:
// an HTTP status code and a stable, machine-readable code for clients. Without
// this, every handler ends up re-deciding "is this a 400 or a 500?", and the
// API's error envelope drifts between endpoints. Centralising the mapping means
// there is exactly one place to change it.
//
// Crucially, the domain and service packages never import net/http. They return
// an apperr with a semantic Code; only the HTTP adapter translates that Code
// into a status. That keeps the dependency arrow pointing inward.
package apperr

import (
	"errors"
	"fmt"
	"net/http"
)

// Code is a stable, machine-readable error classification. Clients may branch
// on these values, so they are part of the public API contract and must not be
// renamed casually.
type Code string

const (
	// CodeValidation means the request was syntactically valid but semantically
	// wrong (e.g. a ragged matrix). Maps to 422.
	CodeValidation Code = "VALIDATION_ERROR"
	// CodeBadRequest means the request could not even be parsed. Maps to 400.
	CodeBadRequest Code = "BAD_REQUEST"
	// CodeUnauthorized means credentials are missing or invalid. Maps to 401.
	CodeUnauthorized Code = "UNAUTHORIZED"
	// CodeNotFound maps to 404.
	CodeNotFound Code = "NOT_FOUND"
	// CodeUpstreamUnavailable means a downstream dependency failed in a way that
	// is not our fault and may be transient. Maps to 502.
	CodeUpstreamUnavailable Code = "UPSTREAM_UNAVAILABLE"
	// CodeUpstreamTimeout means a downstream dependency exceeded its deadline.
	// Distinguished from UNAVAILABLE because it is the signal clients should use
	// to decide whether retrying is safe. Maps to 504.
	CodeUpstreamTimeout Code = "UPSTREAM_TIMEOUT"
	// CodeInternal is the catch-all. Its message is deliberately generic when
	// rendered, because internal failure details are an information leak.
	CodeInternal Code = "INTERNAL_ERROR"
)

// FieldError attaches a validation failure to a specific location in the
// payload. `Field` uses JSON-pointer-ish dotted/indexed paths (e.g. "matrix[2]")
// so a frontend can highlight the offending input without string parsing.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Error is the application error carried across layers.
//
// It implements `error` and supports errors.Is/As unwrapping so that a low-level
// cause (a net.Error, a JSON syntax error) is preserved for logging while the
// client only ever sees Code/Message/Details.
type Error struct {
	Code    Code
	Message string
	Details []FieldError
	// cause is the wrapped underlying error. It is unexported and never
	// serialised: it exists for logs, not for clients.
	cause error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap exposes the cause to errors.Is / errors.As.
func (e *Error) Unwrap() error { return e.cause }

// WithCause attaches an underlying error for diagnostics. Returns the receiver
// to allow fluent construction.
func (e *Error) WithCause(cause error) *Error {
	e.cause = cause
	return e
}

// HTTPStatus is the single source of truth for Code -> status translation.
//
// A note for reviewers: 422 (rather than 400) is used for semantic validation
// failures because the request *was* well-formed JSON that we understood and
// chose to reject. 400 is reserved for payloads we could not parse at all. This
// distinction is genuinely useful to clients: a 400 means "your serialiser is
// broken", a 422 means "your data is wrong".
func (e *Error) HTTPStatus() int {
	switch e.Code {
	case CodeValidation:
		return http.StatusUnprocessableEntity
	case CodeBadRequest:
		return http.StatusBadRequest
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeNotFound:
		return http.StatusNotFound
	case CodeUpstreamUnavailable:
		return http.StatusBadGateway
	case CodeUpstreamTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

// --- Constructors ------------------------------------------------------------
// Constructors exist so that call sites read as prose and cannot forget to set
// a Code (a zero-valued Code would silently become a 500).

// Validation builds a 422 error, optionally carrying per-field details.
func Validation(message string, details ...FieldError) *Error {
	return &Error{Code: CodeValidation, Message: message, Details: details}
}

// BadRequest builds a 400 error for unparseable input.
func BadRequest(message string) *Error {
	return &Error{Code: CodeBadRequest, Message: message}
}

// Unauthorized builds a 401 error.
//
// The message is intentionally vague at call sites ("invalid credentials" rather
// than "no such user" / "wrong password"): distinguishing the two turns the
// login endpoint into a user-enumeration oracle.
func Unauthorized(message string) *Error {
	return &Error{Code: CodeUnauthorized, Message: message}
}

// UpstreamUnavailable builds a 502 error.
func UpstreamUnavailable(message string) *Error {
	return &Error{Code: CodeUpstreamUnavailable, Message: message}
}

// UpstreamTimeout builds a 504 error.
func UpstreamTimeout(message string) *Error {
	return &Error{Code: CodeUpstreamTimeout, Message: message}
}

// Internal builds a 500 error. Prefer passing the real cause so it is logged.
func Internal(message string) *Error {
	return &Error{Code: CodeInternal, Message: message}
}

// From normalises any error into an *Error.
//
// This is the seam that guarantees the HTTP layer always has something to
// render: an unexpected error from a third-party library becomes a generic 500
// rather than leaking its internals to the client.
func From(err error) *Error {
	if err == nil {
		return nil
	}
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr
	}
	return Internal("an unexpected error occurred").WithCause(err)
}
