// Package events models structured product and exposure events, schema
// governance via veto, identity aliasing, and PII redaction.
package events

import "github.com/luminyra/errs"

const (
	CodeNotFound        = "MAST_NOT_FOUND"
	CodeInvalidArgument = "MAST_INVALID_ARGUMENT"
	CodeRateLimited     = "MAST_RATE_LIMITED"
)

func ErrNotFound(msg string) error {
	return errs.New(msg, errs.Code.Attr(CodeNotFound), errs.Public.Attr(msg))
}

func ErrInvalid(msg string, err error) error {
	if err != nil {
		return errs.Wrap(err, msg, errs.Code.Attr(CodeInvalidArgument), errs.Public.Attr(msg))
	}
	return errs.New(msg, errs.Code.Attr(CodeInvalidArgument), errs.Public.Attr(msg))
}

func ErrRateLimited(msg string) error {
	return errs.New(msg, errs.Code.Attr(CodeRateLimited), errs.Public.Attr(msg))
}
