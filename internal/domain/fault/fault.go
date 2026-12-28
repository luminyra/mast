// Package fault makes the errors that mast's API answers with: each has a
// code and a message that a caller may see.
package fault

import "github.com/luminyra/errs"

const (
	CodeNotFound        = "MAST_NOT_FOUND"
	CodeInvalidArgument = "MAST_INVALID_ARGUMENT"
	CodeConflict        = "MAST_CONFLICT"
	CodeRateLimited     = "MAST_RATE_LIMITED"
	CodeUnavailable     = "MAST_UNAVAILABLE"
	CodePrecondition    = "MAST_FAILED_PRECONDITION"
)

// NotFound reports that what the caller names does not exist.
func NotFound(msg string) error { return coded(CodeNotFound, msg) }

// Conflict reports that something changed since the caller read it, or is
// another's already.
func Conflict(msg string) error { return coded(CodeConflict, msg) }

// RateLimited reports that the caller has to slow down.
func RateLimited(msg string) error { return coded(CodeRateLimited, msg) }

// Unavailable reports that the caller has to try again later.
func Unavailable(msg string) error { return coded(CodeUnavailable, msg) }

// Precondition reports that what the caller names is not in a state for it.
func Precondition(msg string) error { return coded(CodePrecondition, msg) }

// Invalid reports a request that cannot be taken. err, which may be nil, is
// the cause, for the log.
func Invalid(msg string, err error) error {
	if err != nil {
		return errs.Wrap(err, msg, errs.Code.Attr(CodeInvalidArgument), errs.Public.Attr(msg))
	}
	return coded(CodeInvalidArgument, msg)
}

func coded(code, msg string) error {
	return errs.New(msg, errs.Code.Attr(code), errs.Public.Attr(msg))
}

// Refused reports whether err is a client or domain refusal (4xx-class mast
// fault), as opposed to an internal error or unavailability (CodeUnavailable).
// Intended for writ.RefusedWhen and otelwrit.RefusedWhen.
func Refused(err error) bool {
	code, ok := errs.Code.Outer(err)
	if !ok {
		return false
	}
	switch code {
	case CodeNotFound, CodeInvalidArgument, CodeConflict, CodeRateLimited, CodePrecondition:
		return true
	default:
		return false
	}
}
