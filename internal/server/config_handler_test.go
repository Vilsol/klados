package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

func TestConfigHandler_SetRealtimeLoading(t *testing.T) {
	ctx := context.Background()
	cfg := config.DefaultConfig()
	h := NewConfigHandler(services.NewConfigService(testLogCtx, cfg))

	_, err := h.SetRealtimeLoading(ctx, &kladosv1.ConfigSetRealtimeLoadingRequest{LoadingJson: []byte(`{"metadataFirst":true,"fullSweep":"onDemand"}`)})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, config.ResolvedLoading{MetadataFirst: true, FullSweep: config.FullSweepOnDemand}, cfg.LoadingSettings().For("c"))

	res, err := h.GetConfig(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	var got struct {
		Realtime struct {
			Loading config.LoadingConfig `json:"loading"`
		} `json:"realtime"`
	}
	testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &got))
	testza.AssertTrue(t, *got.Realtime.Loading.MetadataFirst)
	testza.AssertEqual(t, config.FullSweepOnDemand, got.Realtime.Loading.FullSweep)

	_, err = h.SetRealtimeLoading(ctx, &kladosv1.ConfigSetRealtimeLoadingRequest{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, config.ResolvedLoading{MetadataFirst: false, FullSweep: config.FullSweepAlways}, cfg.LoadingSettings().For("c"), "empty resets to the defaults")

	for name, raw := range map[string]string{"unknown sweep": `{"fullSweep":"sometimes"}`, "not json": `{`} {
		_, err = h.SetRealtimeLoading(ctx, &kladosv1.ConfigSetRealtimeLoadingRequest{LoadingJson: []byte(raw)})
		cerr, ok := errors.AsType[*connect.Error](err)
		testza.AssertTrue(t, ok, name)
		testza.AssertEqual(t, connect.CodeInvalidArgument, cerr.Code(), name)
		testza.AssertNotEqual(t, "", cerr.Message(), name)
	}
	testza.AssertEqual(t, config.ResolvedLoading{MetadataFirst: false, FullSweep: config.FullSweepAlways}, cfg.LoadingSettings().For("c"))
}
