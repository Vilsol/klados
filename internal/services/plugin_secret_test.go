package services

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"maps"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

const planted = "pl4nted-v4lue"

var plantedB64 = base64.StdEncoding.EncodeToString([]byte(planted))

var getSecrets = []any{map[string]any{"group": "", "version": "v1", "resource": "secrets", "verbs": []any{"get"}}}

const secretTab = `schema: ui/1.0
slot: detailTab
id: tab
label: Tab
gvr: core.v1.secrets
blocks:
  - fields:
      items:
        - {label: Password, value: {secret: {key: "'password'"}}}
`

// revealer is a door whose plugin shows a value of the Secret db, on a tab of
// that Secret.
type revealer struct {
	*door
	log *recordingHandler
}

func newRevealer(t *testing.T) *revealer {
	return &revealer{door: newDoorWith(t, getSecrets, map[string]string{"tab": secretTab}), log: &recordingHandler{}}
}

func (r *revealer) show() SecretRequest {
	obj := map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "db", "namespace": "default", "uid": "u1", "resourceVersion": "7"}, "data": map[string]any{"password": plantedB64}}
	r.open("detailTab", "tab", "", obj)
	f := r.panels.shown[r.revs]
	f.then.Object = ui.StripObject(secretsGVR, obj)
	f.secrets = ui.Evaluate(context.Background(), f.template, f.then).Secrets
	return SecretRequest{Plugin: "pp", Slot: "detailTab", Template: "tab", Context: r.id, Revision: r.revs, TargetUID: "u1", Secret: ui.SecretKey{Namespace: "default", Name: "db", Key: "password"}, Client: "test"}
}

func (r *revealer) reveal(req SecretRequest) (string, error) {
	return r.svc.RevealSecret(slox.Into(context.Background(), slog.New(r.log)), req)
}

// refused reveals nothing, and says why, also in the log, without the value.
func (r *revealer) refused(t *testing.T, code RefusalCode, req SecretRequest) {
	t.Helper()
	value, err := r.reveal(req)
	testza.AssertEqual(t, "", value)
	testza.AssertNotNil(t, err)
	if err == nil {
		return
	}
	testza.AssertEqual(t, code, failure(err).Refusal, err.Error())
	last := r.log.records[len(r.log.records)-1]
	testza.AssertEqual(t, []string{"secret value refused", string(code)}, []string{last.msg, last.attrs["refusal"]})
	r.silent(t, err.Error())
}

func (r *revealer) silent(t *testing.T, also ...any) {
	t.Helper()
	all := fmt.Sprintf("%+v %+v", r.log, also)
	testza.AssertNotContains(t, all, planted)
	testza.AssertNotContains(t, all, plantedB64)
}

func TestRevealSecret(t *testing.T) {
	r := newRevealer(t)
	req := r.show()
	value, err := r.reveal(req)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, plantedB64, value)
	req.Copy = true
	_, err = r.reveal(req)
	testza.AssertNoError(t, err)
	r.silent(t)
	testza.AssertLen(t, r.log.records, 2)
	for i, purpose := range []string{"reveal", "copy"} {
		line := r.log.records[i]
		testza.AssertEqual(t, "secret value read", line.msg)
		for k, want := range map[string]string{"for": purpose, "client": "test", "plugin": "pp", "template": "tab", "cluster": "prod", "namespace": "default", "name": "db", "uid": "u1", "key": "password"} {
			testza.AssertEqual(t, want, line.attrs[k], k)
		}
	}
	testza.AssertLen(t, r.api.writes, 0)

	// It is a read.
	testza.AssertNoError(t, r.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	_, err = r.reveal(req)
	testza.AssertNoError(t, err)
}

func TestRevealSecret_Refuses(t *testing.T) {
	r := newRevealer(t)
	req := r.show()
	for name, c := range map[string]struct {
		code   RefusalCode
		change func(q *SecretRequest)
	}{
		"another key":      {RefusedNoAction, func(q *SecretRequest) { q.Secret.Key = "other" }},
		"another Secret":   {RefusedNoAction, func(q *SecretRequest) { q.Secret.Name = "other" }},
		"another state":    {RefusedRevision, func(q *SecretRequest) { q.Revision += 9 }},
		"another object":   {RefusedObject, func(q *SecretRequest) { q.TargetUID = "u2" }},
		"another cluster":  {RefusedInvalid, func(q *SecretRequest) { q.Context = "k0" }},
		"another template": {RefusedTemplate, func(q *SecretRequest) { q.Template = "other" }},
	} {
		t.Run(name, func(t *testing.T) {
			other := req
			c.change(&other)
			r.refused(t, c.code, other)
		})
	}
	testza.AssertLen(t, r.api.calls, 0)

	path := "/api/v1/namespaces/default/secrets/db"
	obj := r.api.get(path)
	serve := func(change func(o map[string]any)) {
		o := maps.Clone(obj)
		change(o)
		r.api.put(path, o)
	}
	serve(func(o map[string]any) { o["data"] = map[string]any{"user": plantedB64} })
	r.refused(t, RefusedNoAction, req)
	serve(func(o map[string]any) {
		o["metadata"] = map[string]any{"name": "db", "namespace": "default", "uid": "u2"}
	})
	r.refused(t, RefusedObject, req)
	// client-go says of this answer that it has no kind, and quotes all of it.
	serve(func(o map[string]any) { delete(o, "kind") })
	r.refused(t, RefusedUnavailable, req)
	r.api.put(path, nil)
	r.refused(t, RefusedObject, req)

	r.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions = nil
	r.refused(t, RefusedPermission, req)
}

func TestRevealSecret_ClusterDown(t *testing.T) {
	r := newRevealer(t)
	req := r.show()
	testza.AssertNoError(t, r.mgr.Disconnect(r.id))
	r.refused(t, RefusedUnavailable, req)
}
