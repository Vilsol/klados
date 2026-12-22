package inproc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// saver is a client that may write, with what cluster a was sent.
type saver struct {
	*client
	sent []string
	// refuse answers a write in place of the cluster.
	refuse func(w http.ResponseWriter)
}

func newSaver(t *testing.T, allowed bool) *saver {
	cfg := uitest.Pods(3)
	cfg.Count["core.v1.secrets"] = 3
	m := uitest.New(t, map[string]synthetic.Config{"a": cfg})
	m.AllowWrites = allowed
	s := &saver{client: start(t, m)}
	m.Clusters["a"].Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				s.sent = append(s.sent, string(body))
				if s.refuse != nil {
					s.refuse(w)
					return
				}
			}
			api.ServeHTTP(w, r)
		})
	})
	s.connected("a")
	return s
}

func (s *saver) read(ref realtime.ObjectRef, managed bool) (got backend.YAML) {
	s.t.Helper()
	s.ReadYAML(context.Background(), ref, managed, func(y backend.YAML, err error) {
		testza.AssertNoError(s.t, err)
		got = y
	})
	s.Until(s.t, "the object", func() bool { return got.Text != "" })
	return got
}

func (s *saver) save(ref realtime.ObjectRef, base backend.YAML, text string) (saved backend.YAML, failed error) {
	s.t.Helper()
	done := false
	s.SaveYAML(context.Background(), ref, base, text, false, func(y backend.YAML, err error) { saved, failed, done = y, err, true })
	s.Until(s.t, "the save", func() bool { return done })
	return saved, failed
}

func TestSaveYAML(t *testing.T) {
	s := newSaver(t, true)
	ref := pod(s.client, "a", 1)
	base := s.read(ref, false)
	text := strings.Replace(base.Text, "\nspec:\n", "\nspec:\n  # why\n  big: 9007199254740993\n", 1)
	// Whatever becomes of the version in the text, it is saved as the one read.
	text = strings.Replace(text, `resourceVersion: "`+base.ResourceVersion+`"`, `resourceVersion: "1"`, 1)

	saved, err := s.save(ref, base, text)
	testza.AssertNoError(t, err)
	testza.AssertContains(t, saved.Text, "\n  big: ")
	testza.AssertNotEqual(t, base.ResourceVersion, saved.ResourceVersion)
	testza.AssertEqual(t, base.UID, saved.UID)
	testza.AssertEqual(t, saved, s.read(ref, false))
	testza.AssertLen(t, s.sent, 1)
	testza.AssertEqual(t, []string{"PUT /api/v1/namespaces/" + ref.Namespace + "/pods/" + ref.Name}, s.m.Clusters["a"].Writes())
	testza.AssertContains(t, s.sent[0], `"big":9007199254740993`)
	testza.AssertContains(t, s.sent[0], `"resourceVersion":"`+base.ResourceVersion+`"`)
	testza.AssertNotContains(t, s.sent[0], "managedFields", "the cluster keeps its own")

	// Of a version that is not the newest any more.
	_, err = s.save(ref, base, text)
	testza.AssertTrue(t, apierrors.IsConflict(err), "%v", err)
	testza.AssertEqual(t, saved, s.read(ref, false))
}

func TestSaveYAML_SendsNothing(t *testing.T) {
	s := newSaver(t, true)
	ref := pod(s.client, "a", 1)
	base := s.read(ref, false)
	other := s.m.Clusters["a"].API.Name(synthetic.GVRPods, 2)
	line := func(sub string) int { return 1 + strings.Count(base.Text[:strings.Index(base.Text, sub)], "\n") }
	for name, c := range map[string]struct {
		text string
		line int
	}{
		"no YAML":           {base.Text + "a: b: c\n", 1 + strings.Count(base.Text, "\n")},
		"nothing":           {"", 0},
		"another name":      {strings.Replace(base.Text, "  name: "+ref.Name+"\n", "  name: "+other+"\n", 1), line("  name: " + ref.Name)},
		"no name":           {strings.Replace(base.Text, "  name: "+ref.Name+"\n", "", 1), line("metadata:")},
		"another namespace": {strings.Replace(base.Text, "  namespace: "+ref.Namespace, "  namespace: other", 1), line("  namespace: ")},
	} {
		_, err := s.save(ref, base, c.text)
		at, is := errors.AsType[*yamledit.Error](err)
		testza.AssertTrue(t, is, "%s: %v", name, err)
		if is {
			testza.AssertEqual(t, c.line, at.Line, name)
		}
	}
	testza.AssertLen(t, s.m.Clusters["a"].Writes(), 0)
}

func TestSaveYAML_ReadOnly(t *testing.T) {
	for name, allowed := range map[string]bool{"without the flag": false, "by its settings": true} {
		s := newSaver(t, allowed)
		ref := pod(s.client, "a", 1)
		base := s.read(ref, false)
		if allowed {
			testza.AssertNoError(t, s.svc.Settings.Update(func(c *config.Config) {
				yes := true
				c.Clusters = map[string]*config.ClusterPrefs{string(s.id("a")): {ReadOnly: &yes}}
			}))
		}
		_, err := s.save(ref, base, strings.Replace(base.Text, "\nspec:\n", "\nspec:\n  a: b\n", 1))
		_, is := errors.AsType[*services.ReadOnlyError](err)
		testza.AssertTrue(t, is, "%s: %v", name, err)
		testza.AssertLen(t, s.m.Clusters["a"].Writes(), 0, name)
		s.stop()
		s.svc = nil
	}
}

func TestSaveYAML_Uncertain(t *testing.T) {
	s := newSaver(t, true)
	ref := pod(s.client, "a", 1)
	base := s.read(ref, false)
	held, release := s.m.Clusters["a"].Hold(func(r *http.Request) bool { return r.Method == http.MethodPut })
	defer release()
	var failed error
	s.SaveYAML(context.Background(), ref, base, strings.Replace(base.Text, "\nspec:\n", "\nspec:\n  a: b\n", 1), false, func(_ backend.YAML, err error) { failed = err })
	<-held
	s.m.Clusters["a"].Net.Refuse()
	s.Until(t, "the answer", func() bool { return failed != nil })
	_, uncertain := errors.AsType[*cluster.UncertainWriteError](failed)
	testza.AssertTrue(t, uncertain, "%v", failed)
	testza.AssertLen(t, s.m.Clusters["a"].Writes(), 1, "it is not sent again")
}

// The values of a Secret are in no log, whatever becomes of it.
func TestSaveYAML_LogsNoValues(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(before)
	s := newSaver(t, true)
	api := s.m.Clusters["a"].API
	ref := realtime.ObjectRef{Context: string(s.id("a")), GVR: "core.v1.secrets", Namespace: api.Namespace("core.v1.secrets", 0), Name: api.Name("core.v1.secrets", 0)}
	base := s.read(ref, false)
	value := base64.StdEncoding.EncodeToString([]byte("hunter2-hunter2"))
	text := base.Text + "stringData:\n  password: " + value + "\n"
	s.refuse = func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: 422, Reason: metav1.StatusReasonInvalid,
			Message: "invalid: " + value, Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Field: "stringData[password]", Message: "Invalid value: " + value}}}})
	}
	_, err := s.save(ref, base, text)
	refused, is := errors.AsType[*yamledit.Refused](err)
	testza.AssertTrue(t, is, "%v", err)
	testza.AssertEqual(t, strings.Count(text, "\n"), refused.At[0].Line)
	s.refuse = nil
	_, err = s.save(ref, base, text)
	testza.AssertNoError(t, err)
	_, err = s.save(ref, base, text)
	testza.AssertTrue(t, apierrors.IsConflict(err))
	testza.AssertNotContains(t, log.String(), value)
}
