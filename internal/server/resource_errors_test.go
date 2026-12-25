package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/Vilsol/klados/internal/services"
)

func TestAPIErrorCodes(t *testing.T) {
	pods := schema.GroupResource{Resource: "pods"}
	// What an admission webhook's denial looks like on the wire.
	webhookDenial := &apierrors.StatusError{ErrStatus: metav1.Status{
		Status: metav1.StatusFailure, Code: 403, Reason: metav1.StatusReasonForbidden,
		Message: `admission webhook "policy.example.com" denied the request: no latest tags`,
	}}
	policyDenial := apierrors.NewInvalid(schema.GroupKind{Kind: "Pod"}, "p",
		field.ErrorList{field.Forbidden(field.NewPath("spec"), `ValidatingAdmissionPolicy "no-latest" denied request`)})

	cases := []struct {
		name string
		err  error
		code connect.Code
	}{
		{"conflict", apierrors.NewConflict(pods, "p", errors.New("modified")), connect.CodeAborted},
		{"not found", apierrors.NewNotFound(pods, "p"), connect.CodeNotFound},
		{"already exists", apierrors.NewAlreadyExists(pods, "p"), connect.CodeAlreadyExists},
		{"forbidden", apierrors.NewForbidden(pods, "p", errors.New("rbac")), connect.CodePermissionDenied},
		{"webhook denial", webhookDenial, connect.CodePermissionDenied},
		{"policy denial", policyDenial, connect.CodeInvalidArgument},
		{"unauthorized", apierrors.NewUnauthorized("token expired"), connect.CodeUnauthenticated},
		{"invalid", apierrors.NewInvalid(schema.GroupKind{Kind: "Pod"}, "p", nil), connect.CodeInvalidArgument},
		{"bad request", apierrors.NewBadRequest("bad"), connect.CodeInvalidArgument},
		{"timeout", apierrors.NewTimeoutError("slow", 1), connect.CodeDeadlineExceeded},
		{"server timeout", apierrors.NewServerTimeout(pods, "get", 1), connect.CodeDeadlineExceeded},
		{"too many requests", apierrors.NewTooManyRequests("slow down", 1), connect.CodeResourceExhausted},
		{"service unavailable", apierrors.NewServiceUnavailable("down"), connect.CodeUnavailable},
		{"method not supported", apierrors.NewMethodNotSupported(pods, "patch"), connect.CodeUnimplemented},
		{"internal", apierrors.NewInternalError(errors.New("boom")), connect.CodeInternal},
		{"wrapped", fmt.Errorf("updating x: %w", apierrors.NewConflict(pods, "p", errors.New("modified"))), connect.CodeAborted},
		{"deadline", fmt.Errorf("getting x: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded},
		{"canceled", context.Canceled, connect.CodeCanceled},
		{"untried", fmt.Errorf("x: %w", &services.UntriedError{Why: "why"}), connect.CodeFailedPrecondition},
		{"plain error", errors.New(`not connected to "ctx"`), connect.CodeUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cerr, ok := errors.AsType[*connect.Error](apiError(tc.err))
			testza.AssertTrue(t, ok)
			testza.AssertEqual(t, tc.code, cerr.Code())
			testza.AssertEqual(t, tc.err.Error(), cerr.Message())
			testza.AssertTrue(t, errors.Is(cerr, tc.err), "keeps the cause")
		})
	}
	testza.AssertNil(t, apiError(nil))
}

// A handler that says CodeUnknown by itself hides what the cluster said.
func TestHandlersLeaveTheCodeToAPIError(t *testing.T) {
	files, err := filepath.Glob("*.go")
	testza.AssertNoError(t, err)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "resource_errors.go" {
			continue
		}
		src, err := os.ReadFile(f)
		testza.AssertNoError(t, err)
		testza.AssertFalse(t, bytes.Contains(src, []byte("connect.CodeUnknown")), f)
	}
}
