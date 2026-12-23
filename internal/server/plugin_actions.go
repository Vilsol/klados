package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/services"
)

var actionStatuses = map[services.ActionStatus]kladosv1.PluginRunActionResponse_Status{
	services.ActionDone:      kladosv1.PluginRunActionResponse_STATUS_OK,
	services.ActionSent:      kladosv1.PluginRunActionResponse_STATUS_SENT,
	services.ActionConfirm:   kladosv1.PluginRunActionResponse_STATUS_CONFIRM,
	services.ActionRefused:   kladosv1.PluginRunActionResponse_STATUS_REFUSED,
	services.ActionFailed:    kladosv1.PluginRunActionResponse_STATUS_ERROR,
	services.ActionUncertain: kladosv1.PluginRunActionResponse_STATUS_UNCERTAIN,
	services.ActionRunning:   kladosv1.PluginRunActionResponse_STATUS_RUNNING,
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
	services.RefusedInput:       kladosv1.PluginRunActionResponse_REFUSAL_INPUT,
}

// RunAction only translates: PluginService.RunAction, which a frontend in the
// same process calls directly, checks and decides everything.
func (h *PluginHandler) RunAction(ctx context.Context, req *kladosv1.PluginRunActionRequest) (*kladosv1.PluginRunActionResponse, error) {
	return actionResponse(h.svc.RunAction(ctx, actionRequest(ctx, req)))
}

func (h *PluginHandler) PreviewAction(ctx context.Context, req *kladosv1.PluginRunActionRequest) (*kladosv1.PluginRunActionResponse, error) {
	return actionResponse(h.svc.PreviewAction(ctx, actionRequest(ctx, req)))
}

func (h *PluginHandler) PanelText(_ context.Context, req *kladosv1.PluginPanelTextRequest) (*kladosv1.PluginPanelTextResponse, error) {
	p := req.GetPanel()
	text, err := h.svc.PanelText(services.PanelTextRequest{
		Plugin: p.GetPluginName(), Slot: p.GetSlot(), Template: p.GetTemplateId(), Context: p.GetContext(), Revision: p.GetRevision(), Key: req.GetKey(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	}
	return &kladosv1.PluginPanelTextResponse{Text: text}, nil
}

var revealCodes = map[services.RefusalCode]connect.Code{
	services.RefusedRevision:   connect.CodeNotFound,
	services.RefusedNoAction:   connect.CodeNotFound,
	services.RefusedPermission: connect.CodePermissionDenied,
}

// RevealSecret answers with a value of a Secret: nothing on its way may keep it.
func (h *PluginHandler) RevealSecret(ctx context.Context, req *kladosv1.PluginRevealSecretRequest) (*kladosv1.PluginRevealSecretResponse, error) {
	p := req.GetPanel()
	value, err := h.svc.RevealSecret(ctx, services.SecretRequest{
		Plugin: p.GetPluginName(), Slot: p.GetSlot(), Template: p.GetTemplateId(), Context: p.GetContext(), Revision: p.GetRevision(), TargetUID: p.GetTargetUid(),
		Secret: ui.SecretKey{Namespace: req.GetNamespace(), Name: req.GetName(), Key: req.GetKey()}, Copy: req.GetCopy(), Client: clientName(ctx),
	})
	if refusal, ok := errors.AsType[*services.ActionRefusal](err); ok {
		code, known := revealCodes[refusal.Code]
		if !known {
			code = connect.CodeFailedPrecondition
		}
		return nil, connect.NewError(code, err.Error()).WithCause(err)
	}
	if err != nil {
		return nil, err // the cluster's: the interceptor has its code
	}
	return &kladosv1.PluginRevealSecretResponse{Base64: value}, nil
}

func (h *PluginHandler) ListRecentActions(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.RecentActions(req.GetName()))
}

func (h *PluginHandler) ListOperations(context.Context, *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.Operations())
}

func (h *PluginHandler) CancelOperation(_ context.Context, req *kladosv1.PluginOperationRequest) (*kladosv1.EmptyResponse, error) {
	if err := h.svc.CancelOperation(req.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

// clientName is what the log calls whoever sent the request.
func clientName(ctx context.Context) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return "rpc"
	}
	// A browser is one client, however many connections it has.
	host, _, err := net.SplitHostPort(info.PeerAddr)
	if err != nil {
		host = info.PeerAddr
	}
	return "rpc " + host
}

func actionRequest(ctx context.Context, req *kladosv1.PluginRunActionRequest) services.ActionRequest {
	p := req.GetPanel()
	in := services.ActionRequest{
		Invocation: req.GetInvocationId(),
		Plugin:     p.GetPluginName(), Slot: p.GetSlot(), Template: p.GetTemplateId(), Context: p.GetContext(),
		Revision: p.GetRevision(), TargetUID: p.GetTargetUid(),
		Action: req.GetAction(), Input: req.GetInputJson(),
		Confirms: req.GetConfirms(), Typed: req.GetTyped(), Undoes: req.GetUndoes(),
		Client: clientName(ctx),
	}
	if r := req.GetRow(); r != nil {
		in.Row = &services.ActionRow{Namespace: r.GetNamespace(), Name: r.GetName(), UID: r.GetUid(), Version: r.GetVersion()}
	}
	return in
}

func actionResponse(res services.ActionResult) (*kladosv1.PluginRunActionResponse, error) {
	out := &kladosv1.PluginRunActionResponse{Status: actionStatuses[res.Status], Refusal: actionRefusals[res.Refusal], Message: res.Message, FieldErrors: res.FieldErrors, OperationId: res.Operation}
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
