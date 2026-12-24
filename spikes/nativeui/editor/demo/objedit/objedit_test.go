package objedit_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/demo/objedit"
)

// One fake cluster for the package: booting klados takes a second.
var eng *core.Engine

func engine(t *testing.T) *core.Engine {
	t.Helper()
	if eng == nil {
		var err error
		eng, err = core.Start(context.Background(), "pods=50,deployments=10,configmaps=10,secrets=10,churn=0")
		if err != nil {
			t.Fatal(err)
		}
	}
	return eng
}

func backend(t *testing.T) objedit.Klados {
	e := engine(t)
	d := e.Deps()
	return objedit.Klados{Resources: d.Resource, Schemas: d.Schema, Context: e.Context}
}

func first(t *testing.T, gvr string) (string, string) {
	c := engine(t).Cluster
	return c.Namespace(gvr, 0), c.Name(gvr, 0)
}

func TestEditSave(t *testing.T) {
	be := backend(t)
	ns, name := first(t, synthetic.GVRConfigMaps)
	o, err := objedit.Open(be, synthetic.GVRConfigMaps, "ConfigMap", ns, name)
	if err != nil {
		t.Fatal(err)
	}
	s := editor.NewSession(o.StartEdit())
	if !s.SetScalar("data.version", `"edited"`) {
		t.Fatalf("no data.version in:\n%s", s.Doc.Text().String())
	}
	if err := o.Save(s.Doc.Text().String()); err != nil {
		t.Fatal(err)
	}
	if o.Editing {
		t.Fatal("a save ends editing")
	}
	got, err := be.GetRaw(synthetic.GVRConfigMaps, ns, name)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := got["data"].(map[string]any); data["version"] != "edited" {
		t.Fatalf("saved data: %v", data)
	}
}

// The product's conflict flow: the object changes at the source while it
// is edited; Save reports the conflict with both versions and keeps the
// text; Refresh moves only the text's resourceVersion and the diff shows
// the user's change against the latest; Apply saves against the new
// version.
func TestConflictRefreshApply(t *testing.T) {
	be := backend(t)
	ns, name := first(t, synthetic.GVRDeployments)
	o, err := objedit.Open(be, synthetic.GVRDeployments, "Deployment", ns, name)
	if err != nil {
		t.Fatal(err)
	}
	s := editor.NewSession(o.StartEdit())
	if !s.SetScalar("spec.replicas", "7") {
		t.Fatal("no spec.replicas")
	}
	mine := s.Doc.Text().String()
	if err := objedit.Bump(engine(t).Cluster, synthetic.GVRDeployments, ns, name); err != nil {
		t.Fatal(err)
	}
	err = o.Save(mine)
	if !errors.Is(err, objedit.ErrConflict) {
		t.Fatalf("save after a change at the source: %v", err)
	}
	if !strings.Contains(o.Conflict, "resourceVersion") || !strings.Contains(o.Conflict, "→") {
		t.Fatalf("banner: %q", o.Conflict)
	}
	if s.Doc.Text().String() != mine {
		t.Fatal("the text must survive a conflict")
	}
	rv, err := o.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	if !s.SetScalar("metadata.resourceVersion", `"`+rv+`"`) {
		t.Fatal("rebase")
	}
	rebased := s.Doc.Text().String()
	if !strings.Contains(rebased, "replicas: 7") || !strings.Contains(rebased, `resourceVersion: "`+rv+`"`) {
		t.Fatalf("refresh keeps the edit and moves the version:\n%s", rebased)
	}
	if err := o.Save(rebased); err != nil {
		t.Fatalf("apply after refresh: %v", err)
	}
	got, _ := be.GetRaw(synthetic.GVRDeployments, ns, name)
	if spec, _ := got["spec"].(map[string]any); spec["replicas"] != int64(7) && spec["replicas"] != float64(7) {
		t.Fatalf("replicas after apply: %v (%T)", spec["replicas"], spec["replicas"])
	}
}

// A Secret is edited from the API server's copy: its values are there,
// while the realtime cache's copy of the same object has them blanked.
func TestSecretFromServerNotCache(t *testing.T) {
	e := engine(t)
	be := backend(t)
	ns, name := first(t, synthetic.GVRSecrets)
	o, err := objedit.Open(be, synthetic.GVRSecrets, "Secret", ns, name)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := o.Full["data"].(map[string]any)
	if len(data) == 0 {
		t.Fatal("no data")
	}
	for k, v := range data {
		if v == "" && k != "ca.crt" {
			t.Fatalf("raw read has a blank value for %s", k)
		}
	}
	// The cache's copy, through the drawer's path, is blanked.
	w, release, err := e.Objects.Watch(e.Ctx(), realtime.ObjectRef{Context: e.Context, GVR: synthetic.GVRSecrets, Namespace: ns, Name: name}, realtime.FidelityFull, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	deadline := time.Now().Add(20 * time.Second)
	for {
		rec, _ := w.Current()
		if rec != nil && !rec.Object.None() {
			var cached map[string]any
			if err := json.Unmarshal(rec.Object.JSON(), &cached); err != nil {
				t.Fatal(err)
			}
			cd, _ := cached["data"].(map[string]any)
			for k, v := range cd {
				if v != "" {
					t.Fatalf("cache copy has a value for %s: the test's premise is wrong", k)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no cached object")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if strings.Contains(o.YAML(nil), `password: ""`) {
		t.Fatal("the editor text came from the cache")
	}
}

func TestChangedFieldsAndFormat(t *testing.T) {
	a := map[string]any{"metadata": map[string]any{"resourceVersion": "1", "name": "x"}, "spec": map[string]any{"a": 1}}
	b := map[string]any{"metadata": map[string]any{"resourceVersion": "2", "name": "x"}, "spec": map[string]any{"a": 2}, "status": map[string]any{}}
	if got := objedit.ChangedFields(a, b); strings.Join(got, ",") != "spec,status" {
		t.Fatalf("changed: %v", got)
	}
	out, err := objedit.Format("b: 1\na:   [x, y]\n")
	if err != nil || out != "a:\n  - x\n  - \"y\"\nb: 1\n" {
		t.Fatalf("format: %q %v", out, err)
	}
	if _, err := objedit.Format("a: [\n"); err == nil {
		t.Fatal("format of broken YAML must fail")
	}
}
