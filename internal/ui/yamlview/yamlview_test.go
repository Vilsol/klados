package yamlview

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// Over a real client and cluster: what a reader sees while an object changes,
// goes, and comes back, and while the cluster does.
func TestView_FollowsItsObject(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	svc, loop := m.Boot(t), uitest.NewLoop()
	svc.App.ClusterManager().QuickMonitorForTest()
	be := inproc.New(svc, loop.Post)
	ctx, end := context.WithCancel(context.Background())
	defer func() { end(); be.Close(); svc.Close() }()
	c := m.Clusters["a"]
	be.Connect(c.ID)

	ref := realtime.ObjectRef{
		Context: string(c.ID), GVR: synthetic.GVRPods,
		Namespace: c.API.Namespace(synthetic.GVRPods, 1), Name: c.API.Name(synthetic.GVRPods, 1),
	}
	changes := 0
	v := Open(ctx, be, ref, Options{Changed: func() { changes++ }})
	testza.AssertEqual(t, Loading, v.Body())
	says := func(tone Tone, part string) {
		t.Helper()
		loop.Until(t, part, func() bool { return strings.HasPrefix(v.Notice().Text, part) })
		testza.AssertEqual(t, tone, v.Notice().Tone)
	}
	loop.Until(t, "the text", func() bool { return v.Body() == Text })
	says(Quiet, "Read at ")
	text := func() string { return v.Session.Doc.Text().String() }
	testza.AssertContains(t, text(), "name: "+ref.Name+"\n")
	testza.AssertNotContains(t, text(), "managedFields")
	testza.AssertTrue(t, changes > 0)

	// A newer version is announced, and the text stays until asked for.
	before, session := text(), v.Session
	testza.AssertNoError(t, c.API.Update(synthetic.GVRPods, 1))
	says(Info, "Changed since it was read at ")
	testza.AssertEqual(t, before, text())
	v.Refresh()
	testza.AssertTrue(t, v.Reading())
	testza.AssertEqual(t, Text, v.Body(), "the old text stays meanwhile")
	says(Quiet, "Read at ")
	testza.AssertNotEqual(t, before, text())
	testza.AssertEqual(t, session, v.Session)

	v.SetManagedFields(true)
	loop.Until(t, "managedFields", func() bool { return !v.Reading() })
	testza.AssertTrue(t, v.ManagedFields())

	testza.AssertNoError(t, c.API.Delete(synthetic.GVRPods, 1))
	says(Bad, "Deleted from the cluster.")
	v.Refresh()
	loop.Until(t, "the answer", func() bool { return !v.Reading() })
	says(Bad, "Deleted from the cluster.")
	testza.AssertContains(t, text(), "name: "+ref.Name+"\n", "what was read can still be")
	testza.AssertNoError(t, c.API.Create(synthetic.GVRPods, 1))
	says(Info, "Deleted and created again since")
	v.Refresh()
	says(Quiet, "Read at ")

	c.Net.Refuse()
	says(Warn, "Cluster unreachable.")
	v.Refresh()
	loop.Until(t, "the answer", func() bool { return !v.Reading() })
	says(Warn, "Cluster unreachable.")

	// Opened now, there is nothing to show, until the cluster is back.
	late := Open(ctx, be, ref, Options{Changed: func() {}})
	loop.Until(t, "the failure", func() bool { return late.Body() == Failed })
	testza.AssertEqual(t, "Cluster unreachable", late.Problem().Title)
	c.Net.Restore()
	says(Quiet, "Read at ")
	loop.Until(t, "the text", func() bool { return late.Body() == Text })

	missing := ref
	missing.Name = "none"
	none := Open(ctx, be, missing, Options{Changed: func() {}})
	loop.Until(t, "the failure", func() bool { return none.Body() == Failed })
	testza.AssertEqual(t, Problem{"Not found", "none is not in the cluster."}, none.Problem())
}

// The values of a Secret are in the text as the cluster has them, in base64,
// though the watch has none.
func TestView_SecretValues(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": {Count: map[string]int{synthetic.GVRSecrets: 5}, Namespaces: 1}})
	svc, loop := m.Boot(t), uitest.NewLoop()
	be := inproc.New(svc, loop.Post)
	ctx, end := context.WithCancel(context.Background())
	defer func() { end(); be.Close(); svc.Close() }()
	c := m.Clusters["a"]
	be.Connect(c.ID)
	v := Open(ctx, be, realtime.ObjectRef{
		Context: string(c.ID), GVR: synthetic.GVRSecrets,
		Namespace: c.API.Namespace(synthetic.GVRSecrets, 1), Name: c.API.Name(synthetic.GVRSecrets, 1),
	}, Options{Changed: func() {}})
	loop.Until(t, "the text and its watch", func() bool { return v.Body() == Text && v.object.Record != nil })

	_, data, ok := strings.Cut(v.Session.Doc.Text().String(), "\ndata:\n")
	testza.AssertTrue(t, ok)
	line, _, _ := strings.Cut(data, "\n")
	key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
	testza.AssertTrue(t, len(value) > 4, "the value of %s", key)
	testza.AssertNotContains(t, string(v.object.Record.Object.JSON()), value)
}

// Closed, it asks for nothing and hears of nothing.
func TestView_EndsWithItsContext(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	svc, loop := m.Boot(t), uitest.NewLoop()
	be := inproc.New(svc, loop.Post)
	defer func() { be.Close(); svc.Close() }()
	c := m.Clusters["a"]
	held, release := c.Hold(func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/pods/") })
	defer release()
	connected := false
	be.WatchContexts(context.Background(), func(list []cluster.KubeContext) {
		connected = len(list) == 1 && list[0].Status == cluster.StatusConnected
	})
	be.Connect(c.ID)
	loop.Until(t, "the connection", func() bool { return connected })
	ctx, end := context.WithCancel(context.Background())
	Open(ctx, be, realtime.ObjectRef{
		Context: string(c.ID), GVR: synthetic.GVRPods,
		Namespace: c.API.Namespace(synthetic.GVRPods, 1), Name: c.API.Name(synthetic.GVRPods, 1),
	}, Options{Changed: func() {
		if ctx.Err() != nil {
			t.Error("it changed after its end")
		}
	}})
	<-held
	end()
	release()
	be.Close()
	loop.Drain()
}

// script is a Backend that answers when the test says so.
type script struct {
	backend.Backend
	reads  []func(backend.YAML, error)
	follow func(backend.Object)
	status func(cluster.ConnectionStatus)
}

func (s *script) WatchContexts(_ context.Context, fn func([]cluster.KubeContext)) {
	s.status = func(status cluster.ConnectionStatus) { fn([]cluster.KubeContext{{ID: "k1", Status: status}}) }
	s.status(cluster.StatusConnected)
}

func (s *script) ReadYAML(ctx context.Context, _ realtime.ObjectRef, _ bool, fn func(backend.YAML, error)) {
	s.reads = append(s.reads, func(y backend.YAML, err error) {
		if ctx.Err() == nil {
			fn(y, err)
		}
	})
}

func (s *script) WatchObject(_ context.Context, _ realtime.ObjectRef, fn func(backend.Object)) {
	s.follow = fn
}

func (s *script) sees(uid, version string, state realtime.SourceState) {
	o := backend.Object{Status: realtime.Status{State: state}}
	if uid != "" {
		o.Record = &realtime.Record{UID: uid, ResourceVersion: version}
	}
	s.follow(o)
}

func TestNotice(t *testing.T) {
	b := &script{}
	v := Open(context.Background(), b, realtime.ObjectRef{Context: "k1", Name: "x"}, Options{Changed: func() {}})
	notice := func(want Tone, prefix string) {
		t.Helper()
		got := v.Notice()
		testza.AssertEqual(t, want, got.Tone)
		testza.AssertTrue(t, strings.HasPrefix(got.Text, prefix), got.Text)
	}
	b.sees("", "", realtime.StateLive)
	testza.AssertEqual(t, Loading, v.Body())
	b.reads[0](backend.YAML{Text: "a: 1\n", UID: "u", ResourceVersion: "99"}, nil)
	// The watch is behind the read: not a change, nor another object.
	b.sees("old", "98", realtime.StateLive)
	notice(Quiet, "Read at ")
	b.sees("u", "100", realtime.StateLive)
	notice(Info, "Changed since")
	b.sees("new", "101", realtime.StateLive)
	notice(Info, "Deleted and created again")
	b.sees("", "", realtime.StateSyncing)
	notice(Quiet, "Read at ")
	b.sees("", "", realtime.StateForbidden)
	notice(Quiet, "Read at ")
	testza.AssertContains(t, v.Notice().Text, "not watched")
	b.sees("", "", realtime.StateRelisting)
	testza.AssertContains(t, v.Notice().Text, "not watched")

	// Another error is said, and stays until a read succeeds or the watch is
	// back from somewhere.
	b.sees("new", "101", realtime.StateLive)
	v.Refresh()
	b.reads[1](backend.YAML{}, errors.New("no such luck"))
	notice(Bad, "Could not read it again: no such luck")
	b.sees("new", "102", realtime.StateLive)
	notice(Bad, "Could not read it again: no such luck")
	b.status(cluster.StatusError)
	b.sees("new", "102", realtime.StateRelisting)
	notice(Warn, "Cluster unreachable.")
	b.status(cluster.StatusConnected)
	notice(Bad, "Could not read it again: no such luck")
	b.sees("new", "102", realtime.StateLive)
	notice(Info, "Deleted and created again")

	// Of two reads the last counts.
	v.Refresh()
	v.Refresh()
	b.reads[2](backend.YAML{Text: "a: 2\n"}, nil)
	testza.AssertTrue(t, v.Reading())
	b.reads[3](backend.YAML{Text: "a: 3\n", UID: "new", ResourceVersion: "102"}, nil)
	testza.AssertEqual(t, "a: 3\n", v.Session.Doc.Text().String())
	notice(Quiet, "Read at ")
}

func TestProblem(t *testing.T) {
	down := fmt.Errorf("getting x: %w", &cluster.UnavailableError{Cluster: "prod", Problem: cluster.Problem{Message: "timeout"}})
	for _, c := range []struct {
		err   error
		title string
	}{
		{down, "Cluster unreachable"},
		{apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "x"), "Not found"},
		{errors.New("not connected"), "Could not read x"},
	} {
		b := &script{}
		v := Open(context.Background(), b, realtime.ObjectRef{Context: "k1", Name: "x"}, Options{Changed: func() {}})
		b.reads[0](backend.YAML{}, c.err)
		testza.AssertEqual(t, Failed, v.Body())
		testza.AssertEqual(t, c.title, v.Problem().Title)
		b.sees("", "", realtime.StateDisconnected)
		testza.AssertEqual(t, 1, len(b.reads))
		b.sees("u", "1", realtime.StateLive)
		testza.AssertEqual(t, 2, len(b.reads), "it is there now")
		b.reads[1](backend.YAML{}, errors.New("forbidden"))
		b.sees("u", "2", realtime.StateLive)
		testza.AssertEqual(t, 2, len(b.reads), "what may not be read is not asked for with every change")
		testza.AssertEqual(t, Problem{"Could not read x", "forbidden"}, v.Problem())
	}
}
