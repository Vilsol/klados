//go:build wasip1

// The cert-manager-ui spike plugin: an enricher that summarises a
// Certificate's conditions as plugins.certManagerUi.{state, message}, and the
// mutating command "renew", which does what `cmctl renew` does: it sets the
// Issuing condition, on which cert-manager issues a new certificate.
//
// plugin_command carries only {id, context}, so the host passes the target
// and the time through the plugin's storage (key "renew:target") before
// invoking it; the product would put them in the command payload.
package main

import (
	"encoding/json"

	sdk "github.com/Vilsol/klados-plugin-sdk"
)

const gvr = "cert-manager.io.v1.certificates"

func init() {
	sdk.RegisterEnricher(gvr, enrich)
	sdk.OnCommand("renew", renew)
}

func conditions(obj map[string]any) []map[string]any {
	st, _ := obj["status"].(map[string]any)
	list, _ := st["conditions"].([]any)
	var out []map[string]any
	for _, c := range list {
		if m, ok := c.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func enrich(req sdk.EnrichRequest) (any, error) {
	state, msg := "Unknown", ""
	for _, c := range conditions(req.Object) {
		switch {
		case c["type"] == "Issuing" && c["status"] == "True":
			m, _ := c["message"].(string)
			return map[string]any{"state": "Issuing", "message": m}, nil
		case c["type"] == "Ready":
			msg, _ = c["message"].(string)
			state = "Failed"
			if c["status"] == "True" {
				state = "Ready"
			}
		}
	}
	return map[string]any{"state": state, "message": msg}, nil
}

type target struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Now       string `json:"now"`
}

func renew(req sdk.CommandRequest) {
	raw, ok, err := sdk.Storage.Get("renew:target")
	var t target
	if err == nil && ok {
		err = json.Unmarshal([]byte(raw), &t)
	}
	if err != nil || t.Name == "" {
		sdk.Log.Error("renew: no target")
		return
	}
	obj, err := sdk.K8s.GetIn(sdk.Ref{Context: req.Context}, gvr, t.Namespace, t.Name)
	if err != nil {
		sdk.Log.Error("renew: " + err.Error())
		_ = sdk.Storage.Set("renew:result", "error: "+err.Error())
		return
	}
	var kept []any
	for _, c := range conditions(obj) {
		if c["type"] != "Issuing" {
			kept = append(kept, c)
		}
	}
	// As cmctl renew does it: a condition, through the status subresource.
	status := map[string]any{"conditions": append(kept, map[string]any{
		"type": "Issuing", "status": "True", "reason": "ManuallyTriggered",
		"message": "Certificate re-issuance manually triggered", "lastTransitionTime": t.Now,
	})}
	if _, err := sdk.K8s.Patch(gvr, t.Namespace, t.Name, sdk.Patch{Subresource: "status", Body: map[string]any{"status": status}}); err != nil {
		sdk.Log.Error("renew: " + err.Error())
		_ = sdk.Storage.Set("renew:result", "error: "+err.Error())
		return
	}
	_ = sdk.Storage.Set("renew:result", "ok")
}

func main() {}
