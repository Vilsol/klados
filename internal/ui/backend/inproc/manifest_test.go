package inproc

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const deployments = synthetic.GVRDeployments

func deployment(name string, replicas int) backend.Manifest {
	return backend.Manifest{GVR: deployments, Object: map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name, "namespace": "ns-000"}, "spec": map[string]any{"replicas": int64(replicas)},
	}}
}

func (c *client) try(m backend.Manifest) (got backend.Trial, failed error) {
	c.t.Helper()
	done := false
	c.Try(context.Background(), c.id("a"), m, func(t backend.Trial, err error) { got, failed, done = t, err, true })
	c.Until(c.t, "the trial", func() bool { return done })
	return got, failed
}

func (c *client) send(m backend.Manifest, ticket string) (got backend.Kept, failed error) {
	c.t.Helper()
	done := false
	c.Send(context.Background(), c.id("a"), m, ticket, func(k backend.Kept, err error) { got, failed, done = k, err, true })
	c.Until(c.t, "the answer", func() bool { return done })
	return got, failed
}

func signs(lines []yamledit.Line) (out []string) {
	for _, l := range lines {
		if s := l.Sign(); s == '+' || s == '-' {
			out = append(out, string(s)+strings.TrimSpace(l.Text))
		}
	}
	return out
}

func manifests(t *testing.T, writes bool) (*client, *uitest.Cluster) {
	cfg := uitest.Pods(3)
	cfg.Count[deployments] = 1
	m := uitest.New(t, map[string]synthetic.Config{"a": cfg})
	m.AllowWrites = writes
	c := start(t, m)
	c.connected("a")
	return c, m.Clusters["a"]
}

// A trial is made on any cluster, and changes none; what it is a trial of goes to
// one that may be changed only.
func TestManifest_TryAndSend(t *testing.T) {
	const old, fresh = "/apis/apps/v1/namespaces/ns-000/deployments/app-0000000", "/apis/apps/v1/namespaces/ns-000/deployments/new"
	c, a := manifests(t, false)
	trial, err := c.try(deployment("app-0000000", 9))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, trial.Exists)
	testza.AssertEqual(t, "+replicas: 9", signs(trial.Lines)[1])
	trial, err = c.try(deployment("new", 9))
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, trial.Exists)
	testza.AssertFalse(t, slices.ContainsFunc(signs(trial.Lines), func(l string) bool { return l[0] == '-' }))
	made := deployment("new", 9)
	made.Create = true
	_, err = c.try(made)
	testza.AssertNoError(t, err)
	made.Object["metadata"].(map[string]any)["name"] = "app-0000000"
	_, err = c.try(made)
	testza.AssertTrue(t, apierrors.IsAlreadyExists(err), "got %v", err)
	testza.AssertEqual(t, []string{
		"PATCH " + old + " (dry run)", "PATCH " + fresh + " (dry run)",
		"POST /apis/apps/v1/namespaces/ns-000/deployments (dry run)", "POST /apis/apps/v1/namespaces/ns-000/deployments (dry run)",
	}, a.Tries())
	_, err = c.send(deployment("new", 9), "")
	testza.AssertErrorIs(t, err, services.ErrReadOnly)
	testza.AssertLen(t, a.Writes(), 0)

	c, a = manifests(t, true)
	was, err := c.try(deployment("app-0000000", 9))
	testza.AssertNoError(t, err)
	is, err := c.send(deployment("app-0000000", 9), "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, was.UID, is.UID)
	testza.AssertNotEqual(t, was.ResourceVersion, is.ResourceVersion)
	trial, err = c.try(deployment("app-0000000", 9))
	testza.AssertNoError(t, err)
	testza.AssertNil(t, trial.Lines, "it is as it was applied")
	made = deployment("new", 9)
	made.Create = true
	_, err = c.send(made, "")
	testza.AssertNoError(t, err)
	_, err = c.send(made, "")
	testza.AssertTrue(t, apierrors.IsAlreadyExists(err), "got %v", err)
	testza.AssertEqual(t, []string{"PATCH " + old, "POST /apis/apps/v1/namespaces/ns-000/deployments", "POST /apis/apps/v1/namespaces/ns-000/deployments"}, a.Writes())
}

// The fields of others are named, and are only taken over with the ticket of just that.
func TestManifest_Conflicts(t *testing.T) {
	c, a := manifests(t, true)
	a.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch || r.URL.Query().Get("force") == "true" {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Conflict","code":409,"message":"Apply failed with 1 conflict","details":{"causes":[{"reason":"FieldManagerConflict","message":"conflict with \"hpa\" using apps/v1","field":".spec.replicas"}]}}`)
		})
	})
	trial, err := c.try(deployment("app-0000000", 9))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []services.FieldConflict{{Field: "spec.replicas", Manager: "hpa", From: "3", To: "9"}}, trial.Conflicts)
	testza.AssertEqual(t, "+replicas: 9", signs(trial.Lines)[1])
	_, err = c.send(deployment("app-0000000", 9), "")
	testza.AssertTrue(t, apierrors.IsConflict(err), "got %v", err)
	_, err = c.send(deployment("app-0000000", 8), trial.Ticket)
	testza.AssertTrue(t, apierrors.IsConflict(err), "for another value: %v", err)
	_, err = c.send(deployment("app-0000000", 9), trial.Ticket)
	testza.AssertNoError(t, err)
}

func TestTemplates(t *testing.T) {
	c, _ := manifests(t, false)
	for gvr, want := range map[string]string{deployments: "kind: Deployment", "example.com.v1.widgets": "kind: Widget"} {
		var text string
		c.Templates(context.Background(), c.id("a"), backend.Kind{GVR: gvr, Kind: strings.TrimPrefix(want, "kind: ")}, func(got []resource.Template, err error) {
			testza.AssertNoError(t, err)
			text = got[0].Content
		})
		c.Until(t, gvr, func() bool { return text != "" })
		testza.AssertContains(t, text, want)
	}
}
