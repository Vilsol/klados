package server

import (
	"context"
	"encoding/json"
	"net"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/services"
)

// Neither changes a cluster: a preview is a dry run, which the service refuses
// on a read-only cluster all the same.
func init() {
	readOnlySafe[kladosv1connect.PluginServicePreviewActionProcedure] = true
	readOnlySafe[kladosv1connect.PluginServiceListRecentActionsProcedure] = true
}

var actionStatuses = map[services.ActionStatus]kladosv1.PluginRunActionResponse_Status{
	services.ActionDone:      kladosv1.PluginRunActionResponse_STATUS_OK,
	services.ActionSent:      kladosv1.PluginRunActionResponse_STATUS_SENT,
	services.ActionConfirm:   kladosv1.PluginRunActionResponse_STATUS_CONFIRM,
	services.ActionRefused:   kladosv1.PluginRunActionResponse_STATUS_REFUSED,
	services.ActionFailed:    kladosv1.PluginRunActionResponse_STATUS_ERROR,
	services.ActionUncertain: kladosv1.PluginRunActionResponse_STATUS_UNCERTAIN,
}

var actionRefusals = map[services.RefusalCode]kladosv1.PluginRunActionResponse_Refusal{
	services.RefusedInvalid:     kladosv1.PluginRunActionResponse_REFUSAL_INVALID,
	services.RefusedPlugin:      kladosv1.PluginRunActionResponse_REFUSAL_PLUGIN,
	services.RefusedReloaded:    kladosv1.PluginRunActionResponse_REFUSAL_RELOADED,
	services.RefusedTemplate:    kladosv1.PluginRunActionResponse_REFUSAL_TEMPLATE,
	services.RefusedRevision:    kladosv1.PluginRunActionResponse_REFUSAL_REVISION,
	services.RefusedNoAction:    kladosv1.PluginRunActionResponse_REFUSAL_GONE,
	services.RefusedAmbiguous:   kladosv1.PluginRunActionResponse_REFUSAL_AMBIGUOUS,
	services.RefusedContext:     kladosv1.PluginRunActionResponse_REFUSAL_CONTEXT,
	services.RefusedUnavailable: kladosv1.PluginRunActionResponse_REFUSAL_UNAVAILABLE,
	services.RefusedReadOnly:    kladosv1.PluginRunActionResponse_REFUSAL_READ_ONLY,
	services.RefusedPermission:  kladosv1.PluginRunActionResponse_REFUSAL_PERMISSION,
	services.RefusedObject:      kladosv1.PluginRunActionResponse_REFUSAL_OBJECT,
	services.RefusedDisabled:    kladosv1.PluginRunActionResponse_REFUSAL_DISABLED,
	services.RefusedChanged:     kladosv1.PluginRunActionResponse_REFUSAL_CHANGED,
	services.RefusedTyped:       kladosv1.PluginRunActionResponse_REFUSAL_TYPED,
	services.RefusedUnsupported: kladosv1.PluginRunActionResponse_REFUSAL_UNSUPPORTED,
	services.RefusedBusy:        kladosv1.PluginRunActionResponse_REFUSAL_BUSY,
	services.RefusedEvaluation:  kladosv1.PluginRunActionResponse_REFUSAL_EVALUATION,
}

// RunAction only translates: PluginService.RunAction, which a frontend in the
// same process calls directly, checks and decides everything.
func (h *PluginHandler) RunAction(ctx context.Context, req *kladosv1.PluginRunActionRequest) (*kladosv1.PluginRunActionResponse, error) {
	return actionResponse(h.svc.RunAction(ctx, actionRequest(ctx, req)))
}

func (h *PluginHandler) PreviewAction(ctx context.Context, req *kladosv1.PluginRunActionRequest) (*kladosv1.PluginRunActionResponse, error) {
	return actionResponse(h.svc.PreviewAction(ctx, actionRequest(ctx, req)))
}

func (h *PluginHandler) ListRecentActions(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.RecentActions(req.GetName()))
}

func actionRequest(ctx context.Context, req *kladosv1.PluginRunActionRequest) services.ActionRequest {
	p := req.GetPanel()
	in := services.ActionRequest{
		Invocation: req.GetInvocationId(),
		Plugin:     p.GetPluginName(), Slot: p.GetSlot(), Template: p.GetTemplateId(), Context: p.GetContext(),
		Revision: p.GetRevision(), TargetUID: p.GetTargetUid(),
		Action: req.GetAction(), Input: req.GetInputJson(),
		Confirms: req.GetConfirms(), Typed: req.GetTyped(), Undoes: req.GetUndoes(),
		Client: "rpc",
	}
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		// A browser is one client, however many connections it has.
		host, _, err := net.SplitHostPort(info.PeerAddr)
		if err != nil {
			host = info.PeerAddr
		}
		in.Client = "rpc " + host
	}
	if r := req.GetRow(); r != nil {
		in.Row = &services.ActionRow{Namespace: r.GetNamespace(), Name: r.GetName(), UID: r.GetUid(), Version: r.GetVersion()}
	}
	return in
}

func actionResponse(res services.ActionResult) (*kladosv1.PluginRunActionResponse, error) {
	out := &kladosv1.PluginRunActionResponse{Status: actionStatuses[res.Status], Refusal: actionRefusals[res.Refusal], Message: res.Message}
	if res.Undo != nil {
		out.UndoSeconds = uint32(res.Undo.Seconds)
	}
	for _, part := range []struct {
		to   *[]byte
		from any
		set  bool
	}{
		{&out.ConfirmationJson, res.Confirmation, res.Confirmation != nil},
		{&out.PerformJson, res.Perform, res.Perform != nil},
		{&out.PreviewJson, res.Preview, res.Preview != nil},
		{&out.SuccessJson, res.Success, res.Preview == nil && (res.Status == services.ActionDone || res.Status == services.ActionSent)},
	} {
		if !part.set {
			continue
		}
		b, err := json.Marshal(part.from)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		*part.to = b
	}
	return out, nil
}
