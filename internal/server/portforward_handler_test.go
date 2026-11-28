package server

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

func TestPortForwardHandlerRefusesWhenDisabled(t *testing.T) {
	h := NewPortForwardHandler(&services.PortForwardService{}, false)
	ctx := context.Background()
	calls := map[string]func() error{
		"StartForward": func() error {
			_, err := h.StartForward(ctx, connect.NewRequest(&kladosv1.PortForwardStartRequest{}))
			return err
		},
		"StopForward": func() error {
			_, err := h.StopForward(ctx, connect.NewRequest(&kladosv1.PortForwardIDRequest{}))
			return err
		},
		"ConnectSavedForward": func() error {
			_, err := h.ConnectSavedForward(ctx, connect.NewRequest(&kladosv1.PortForwardSavedRequest{}))
			return err
		},
		"SavePortForward": func() error {
			_, err := h.SavePortForward(ctx, connect.NewRequest(&kladosv1.PortForwardSaveRequest{ForwardJson: []byte("{}")}))
			return err
		},
		"RemoveSavedPortForward": func() error {
			_, err := h.RemoveSavedPortForward(ctx, connect.NewRequest(&kladosv1.PortForwardSavedRequest{}))
			return err
		},
		"SetPortForwardEnabled": func() error {
			_, err := h.SetPortForwardEnabled(ctx, connect.NewRequest(&kladosv1.PortForwardSetEnabledRequest{Enabled: true}))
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

	resp, err := h.ListForwards(ctx, connect.NewRequest(&kladosv1.ContextRequest{Context: "ctx"}))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[]", string(resp.Msg.GetResultJson()))
	resp, err = h.ListSavedPortForwards(ctx, connect.NewRequest(&kladosv1.ContextRequest{Context: "ctx"}))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[]", string(resp.Msg.GetResultJson()))
}
