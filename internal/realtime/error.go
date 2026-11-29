package realtime

import (
	"errors"
	"fmt"
)

// ErrorCode mirrors klados.v1.ErrorCode; the values are equal.
type ErrorCode int32

const (
	CodeUnspecified ErrorCode = iota
	CodeInvalidArgument
	CodeResourceExhausted
	CodeNotFound
	CodeAlreadyExists
	CodeFailedPrecondition
	CodePermissionDenied
	CodeUnimplemented
	CodeUnavailable
	CodeInternal
)

// Error is how backends tell a Session why a subscription failed. Its message
// reaches the user. Any other error becomes CodeInternal.
type Error struct {
	Code    ErrorCode
	Message string
}

func (e *Error) Error() string { return e.Message }

func Errorf(code ErrorCode, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeOf returns err's code: its own for an *Error, CodeInternal otherwise.
func CodeOf(err error) ErrorCode {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return CodeInternal
}
