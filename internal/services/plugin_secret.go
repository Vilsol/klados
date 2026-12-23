package services

import (
	"context"
	"errors"
	"slices"

	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

const gvrSecrets = "core.v1.secrets"

// SecretRequest asks for a value of a Secret that a panel offers to reveal.
type SecretRequest struct {
	// Plugin, Slot, Template and Context say which panel it is, Revision and
	// TargetUID which state of it.
	Plugin, Slot, Template, Context string
	Revision                        uint64
	TargetUID                       string
	Secret                          ui.SecretKey
	// Copy: it goes to the clipboard and is not shown. For the log.
	Copy bool
	// Client says who asks, for the log.
	Client string
}

// RevealSecret reads a value of a Secret, in base64, because the user asked for
// it (docs/PLUGIN_UI.md, 4.3.16). It is the only way in which one gets to a
// panel: a template cannot read it, and nothing keeps it here. The checks are
// those of RunAction, and each request has a line in the log.
func (s *PluginService) RevealSecret(ctx context.Context, req SecretRequest) (string, error) {
	uid, value, err := s.revealSecret(ctx, &req)
	purpose := "reveal"
	if req.Copy {
		purpose = "copy"
	}
	args := []any{"for", purpose, "client", req.Client, "plugin", req.Plugin, "slot", req.Slot, "template", req.Template, "context", req.Context, "cluster", s.clusterName(req.Context)}
	if uid != "" {
		// Else its names may be anything that a template made of an object.
		args = append(args, "namespace", req.Secret.Namespace, "name", req.Secret.Name, "uid", uid)
	}
	if err != nil {
		res := failure(err)
		slox.Info(ctx, "secret value refused", append(args, "refusal", string(res.Refusal))...)
		return "", err
	}
	slox.Info(ctx, "secret value read", append(args, "key", req.Secret.Key)...)
	return value, nil
}

// revealSecret returns the UID of the Secret, too, once it is known. Its errors
// are klados' own and the API server's words: what client-go says of an answer
// that it cannot read quotes it.
func (s *PluginService) revealSecret(ctx context.Context, req *SecretRequest) (uid, value string, err error) {
	lp, _, shown, err := s.panelShown(&ActionRequest{Plugin: req.Plugin, Slot: req.Slot, Template: req.Template, Context: req.Context, Revision: req.Revision, TargetUID: req.TargetUID}, nil)
	if err != nil {
		return "", "", err
	}
	want := req.Secret
	if !slices.Contains(shown.Secrets, want) {
		return "", "", refusal(RefusedNoAction, "the view shows no such value")
	}
	if !s.allowed(lp)(gvrSecrets, "get") {
		return "", "", refusal(RefusedPermission, "plugin %q did not declare get on %s", req.Plugin, gvrSecrets)
	}
	if err := s.connected(req.Context); err != nil {
		return "", "", err
	}
	obj, err := Ask(cluster.ReadsOnly(ctx), s.appService, cluster.Request{Context: req.Context}, func(ctx context.Context, id string) (map[string]any, error) {
		return s.resourceSvc.engine.GetRaw(ctx, id, gvrSecrets, want.Namespace, want.Name)
	})
	if err != nil {
		_, down := cluster.Unavailable(err)
		_, said := errors.AsType[*apierrors.StatusError](err)
		if !down && !said {
			return "", "", refusal(RefusedUnavailable, "%s could not be read", called(want.Name))
		}
		return "", "", objectError(err, want.Name)
	}
	uid = meta(obj, "uid")
	if t := shown.Request.Target; t != nil && t.GVR == gvrSecrets && t.Namespace == want.Namespace && t.Name == want.Name && uid != shown.TargetUID {
		return "", "", sameNameRefusal(want.Name)
	}
	data, _ := obj["data"].(map[string]any)
	value, ok := data[want.Key].(string)
	if !ok {
		return uid, "", refusal(RefusedNoAction, "%s has no such key any more", called(want.Name))
	}
	return uid, value, nil
}
