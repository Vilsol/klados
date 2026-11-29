package server

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

func TestPortForwardHandlerRefusesWhenDisabled(t *testing.T) {
	h := NewPortForwardHandler(&services.PortForwardService{}, false)
	ctx := context.Background()
	calls := map[string]func() error{
		"StartForward": func() error {
			_, err := h.StartForward(ctx, &kladosv1.PortForwardStartRequest{})
			return err
		},
		"StopForward": func() error {
			_, err := h.StopForward(ctx, &kladosv1.PortForwardIDRequest{})
			return err
		},
		"ConnectSavedForward": func() error {
			_, err := h.ConnectSavedForward(ctx, &kladosv1.PortForwardSavedRequest{})
			return err
		},
		"SavePortForward": func() error {
			_, err := h.SavePortForward(ctx, &kladosv1.PortForwardSaveRequest{ForwardJson: []byte("{}")})
			return err
		},
		"RemoveSavedPortForward": func() error {
			_, err := h.RemoveSavedPortForward(ctx, &kladosv1.PortForwardSavedRequest{})
			return err
		},
		"SetPortForwardEnabled": func() error {
			_, err := h.SetPortForwardEnabled(ctx, &kladosv1.PortForwardSetEnabledRequest{Enabled: true})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var cerr *connect.Error
			testza.AssertTrue(t, errors.As(call(), &cerr))
			testza.AssertEqual(t, connect.CodeUnimplemented, cerr.Code())
		})
	}

	resp, err := h.ListForwards(ctx, &kladosv1.ContextRequest{Context: "ctx"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[]", string(resp.GetResultJson()))
	resp, err = h.ListSavedPortForwards(ctx, &kladosv1.ContextRequest{Context: "ctx"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[]", string(resp.GetResultJson()))
}
