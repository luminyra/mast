// Package flags models feature flag environments, drafts, immutable releases,
// diffs, kill switches, and connected backend instance status.
package flags

import (
	"github.com/luminyra/errs"
)

const (
	CodeNotFound        = "MAST_NOT_FOUND"
	CodeInvalidArgument = "MAST_INVALID_ARGUMENT"
	CodeConflict        = "MAST_CONFLICT"
	CodeForbidden       = "MAST_FORBIDDEN"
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

func ErrConflict(msg string) error {
	return errs.New(msg, errs.Code.Attr(CodeConflict), errs.Public.Attr(msg))
}
