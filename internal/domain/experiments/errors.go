// Package experiments models A/B experiments, first-exposure attribution,
// and pure-Go frequentist statistics (two-proportion z-test, Welch's t-test,
// confidence intervals, and sample ratio mismatch chi-square tests).
package experiments

import "github.com/luminyra/errs"

const (
	CodeNotFound        = "MAST_NOT_FOUND"
	CodeInvalidArgument = "MAST_INVALID_ARGUMENT"
	CodeConflict        = "MAST_CONFLICT"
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
