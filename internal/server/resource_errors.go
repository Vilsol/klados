package server

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/services"
)

// apiError carries an error from the Kubernetes API server to the client
// with a Connect code of the same meaning and the server's message intact.
// Anything that is not an API status error arrives as CodeUnknown.
func apiError(err error) error {
	if err == nil {
		return nil
	}
	return connect.NewError(apiErrorCode(err), err.Error()).WithCause(err)
}

// A 409 Conflict is a lost optimistic-concurrency check (a stale
// resourceVersion): Aborted, which tells the client to restart its
// read-modify-write. An admission denial arrives as Forbidden (webhooks,
// 403 by default) or Invalid (policies, 422) and maps with those.
func apiErrorCode(err error) connect.Code {
	switch {
	case apierrors.IsConflict(err):
		return connect.CodeAborted
	case apierrors.IsNotFound(err):
		return connect.CodeNotFound
	case apierrors.IsAlreadyExists(err):
		return connect.CodeAlreadyExists
	case apierrors.IsForbidden(err):
		return connect.CodePermissionDenied
	case apierrors.IsUnauthorized(err):
		return connect.CodeUnauthenticated
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		return connect.CodeInvalidArgument
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err), errors.Is(err, context.DeadlineExceeded):
		return connect.CodeDeadlineExceeded
	case apierrors.IsTooManyRequests(err):
		return connect.CodeResourceExhausted
	case apierrors.IsServiceUnavailable(err):
		return connect.CodeUnavailable
	case apierrors.IsMethodNotSupported(err):
		return connect.CodeUnimplemented
	case apierrors.IsInternalError(err):
		return connect.CodeInternal
	case errors.Is(err, context.Canceled):
		return connect.CodeCanceled
	}
	if _, untried := errors.AsType[*services.UntriedError](err); untried {
		return connect.CodeFailedPrecondition
	}
	return connect.CodeUnknown
}
