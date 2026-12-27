package app

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	thirty = "terminationGracePeriodSeconds: 30"
	sixty  = "terminationGracePeriodSeconds: 60"

	// The first rows of the list.
	edited, other = 29, 28
)

// puts keeps the bodies of the PUTs that a cluster gets.
type puts struct {
	mu     sync.Mutex
	bodies []string
}

func (p *puts) all() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.bodies...)
}

func keepPuts(c *uitest.Cluster) *puts {
	p := &puts{}
	c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				body, _ := io.ReadAll(r.Body)
				p.mu.Lock()
				p.bodies = append(p.bodies, string(body))
				p.mu.Unlock()
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
			api.ServeHTTP(w, r)
		})
	})
	return p
}

// editor is a user who made the grace period of a pod a minute.
func editor(t *testing.T) (*user, *uitest.Cluster, *puts) {
	t.Helper()
	u, prod := writer(t, two())
	sent := keepPuts(prod)
	u.click("item", pod(edited))
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Pod "+pod(edited))
	u.click("button", "Edit")
	u.isAt("textarea", "YAML of Pod "+pod(edited))
	u.replaces(thirty, sixty)
	return u, prod, sent
}

// replaces finds a text in the YAML and types over it.
func (u *user) replaces(old, now string) {
	u.Helper()
	u.replacesIn(u.client.yaml, old, now)
}

func (u *user) replacesIn(v *yamlview.View, old, now string) {
	u.Helper()
	u.press("Ctrl+F")
	u.isAt("textbox", "Find")
	u.press("Ctrl+A")
	u.types(old)
	u.press("Enter")
	doc := v.Model.Session.Doc
	u.until(old, func() bool { return doc.SelectedText() == old })
	u.press("Escape")
	u.isAt("textarea", "YAML of Pod "+pod(edited))
	u.types(now)
	testza.AssertContains(u, doc.Text().String(), now)
}

func (u *user) yaml() string { return u.client.yaml.Model.Session.Doc.Text().String() }

// uncut checks that all of the text that begins like that is on screen.
func (u *user) uncut(begins string) {
	u.Helper()
	found := false
	var walk func(l *gui.Layout, view area)
	walk = func(l *gui.Layout, view area) {
		s := l.Shape
		if s == nil {
			return
		}
		if s.TC != nil && strings.HasPrefix(s.TC.Text, begins) {
			found = true
			if s.X+s.Width > view.right+1 {
				u.Errorf("%q ends at %.0f, and what shows of it at %.0f", s.TC.Text, s.X+s.Width, view.right)
			}
		}
		if s.Clip {
			view = view.and(areaOf(s))
		}
		for i := range l.Children {
			walk(&l.Children[i], view)
		}
	}
	walk(u.w.TestRender(nil), area{0, 0, 1e6, 1e6})
	testza.AssertTrue(u, found, begins)
}

// Exactly the object that was edited is written, once, as the version it was
// edited from.
func TestEditAndSave(t *testing.T) {
	u, prod, sent := editor(t)
	base := prod.API.Changes()
	u.sees("text", "Editing the version of…")
	u.uncut("Editing the version of ")
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertEqual(t, []string{"PUT /api/v1/namespaces/" + prod.API.Namespace(pods, edited) + "/pods/" + pod(edited)}, prod.Writes())
	testza.AssertContains(t, sent.all()[0], `"terminationGracePeriodSeconds":60`)
	testza.AssertNotContains(t, sent.all()[0], "managedFields")
	testza.AssertTrue(t, prod.API.Changes() >= base)

	// It is only read again, and "/" is the list's.
	u.types("x")
	testza.AssertContains(t, u.yaml(), sixty+"\n")
	u.press("Ctrl+E")
	u.isAt("textarea", "YAML of Pod "+pod(edited))
	u.press("Ctrl+End")
	u.types("# / and ?")
	testza.AssertContains(t, u.yaml(), "# / and ?")
	u.misses("dialog", "…")
	testza.AssertLen(t, sent.all(), 1)
}

// Someone else changes the object: that shows while it is edited, and the edit
// goes on top of it.
func TestEditOfWhatChanges(t *testing.T) {
	u, prod, sent := editor(t)
	testza.AssertNoError(t, prod.API.Update(pods, edited))
	u.sees("text", "Changed in the cluster while you edited it: …")
	u.press("Ctrl+S")
	u.sees("text", "Not saved. Changed in the cluster while you edited it: …")
	u.click("button", "What changed in the cluster")
	u.isAt("textarea", "Changes of Pod "+pod(edited))
	u.press("Escape")
	u.isAt("textarea", "YAML of Pod "+pod(edited))
	u.click("button", "Put your changes on top of the version in the cluster")
	u.isAt("textarea", "Changes of Pod "+pod(edited))
	u.click("button", "Back to the text")
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertLen(t, sent.all(), 2)
	testza.AssertContains(t, u.yaml(), sixty)
}

// Whatever would close the object asks first, and the answer that Enter gives
// loses nothing.
func TestUnsavedEdits(t *testing.T) {
	u, prod, sent := editor(t)
	mine := u.yaml()
	for name, leave := range map[string]func(){
		"another row":  func() { u.click("item", pod(other)) },
		"another kind": func() { u.click("treeitem", "Deployments") },
		"the clusters": func() { u.press("Alt+Home") },
		"back":         func() { u.press("Alt+Left") },
		"the cross":    func() { u.click("button", "Close the object") },
		"Cancel":       func() { u.click("button", "Stop editing") },
		"Ctrl+E":       func() { u.press("Ctrl+E") },
		"Ctrl+Q":       func() { u.press("Ctrl+Q") },
		"the window":   func() { gui.DispatchCloseRequest(u.w); u.settle() },
		"disconnect": func() {
			u.press("Ctrl+K")
			u.types("Disconnect prod")
			u.press("Enter")
		},
	} {
		at := u.client.sh.Place()
		leave()
		u.sees("dialog", "Discard your changes?")
		u.isAt("button", "Keep editing")
		u.press("Alt+Home") // nothing else goes on behind it
		if name == "back" {
			u.press("Escape")
		} else {
			u.press("Enter")
		}
		u.misses("dialog", "…")
		u.isAt("textarea", "YAML of Pod "+pod(edited))
		testza.AssertEqual(t, at, u.client.sh.Place(), name)
		testza.AssertEqual(t, mine, u.yaml(), name)
		testza.AssertTrue(t, u.client.yaml.Model.Editing(), name)
		testza.AssertFalse(t, u.w.CloseRequested(), name)
	}
	// Only put over the list or in its place, it stays.
	u.press("Alt+Enter")
	testza.AssertEqual(t, mine, u.yaml())
	u.press("Alt+Enter")

	u.click("item", pod(other))
	u.click("button", "Discard")
	u.sees("textarea", "YAML of Pod "+pod(other))
	u.click("item", pod(edited))
	u.sees("textarea", "YAML of Pod "+pod(edited))
	testza.AssertContains(t, u.yaml(), thirty)
	u.press("Ctrl+Q")
	testza.AssertTrue(t, u.w.CloseRequested(), "there is nothing to ask")
	testza.AssertLen(t, sent.all(), 0)
	testza.AssertLen(t, prod.Writes(), 0)
}

// The cluster is gone from the kubeconfigs in the middle of an edit: the text
// can still be had.
func TestEditOfAClusterThatGoesAway(t *testing.T) {
	u, _, _ := editor(t)
	mine := u.yaml()
	u.client.m.WriteKubeconfig(t, "staging")
	u.sees("dialog", "The cluster went away while you edited")
	u.click("button", "Copy the text")
	u.misses("dialog", "…")
	testza.AssertEqual(t, mine, u.desk.clipboard)
}

// A save that ends after the user went on says what became of it.
func TestLeaveWhileSaving(t *testing.T) {
	u, prod, _ := editor(t)
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPut })
	u.press("Ctrl+S")
	<-held
	u.off("button", "Saving…")
	u.click("item", pod(other))
	u.sees("dialog", "Discard your changes?")
	u.click("button", "Discard")
	u.sees("textarea", "YAML of Pod "+pod(other))
	release()
	u.sees("group", "The YAML of Pod "+pod(edited)+" was saved")

	// Or it ends while the question is there, which is then answered.
	u.click("item", pod(edited))
	u.sees("textarea", "YAML of Pod "+pod(edited))
	u.click("button", "Edit")
	u.replaces(sixty, thirty)
	held, release = prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPut })
	u.press("Ctrl+S")
	<-held
	u.click("item", pod(other))
	u.sees("dialog", "Discard your changes?")
	release()
	u.misses("dialog", "…")
	u.sees("textarea", "YAML of Pod "+pod(other))
}

// Ctrl+E on another tab goes to the YAML, and begins once it was read.
func TestEditFromAnotherTab(t *testing.T) {
	u, _ := writer(t, two())
	u.click("item", pod(edited))
	u.click("tab", "Events")
	u.sees("text", "No events found.")
	u.press("Ctrl+E")
	u.isAt("textarea", "YAML of Pod "+pod(edited))
	u.until("the edit", func() bool { return u.client.yaml.Model.Editing() })
	u.press("Ctrl+E")
	testza.AssertFalse(t, u.client.yaml.Model.Editing())
}

func TestEditWhereNothingMayBeWritten(t *testing.T) {
	refuses := func(u *user, why string) {
		u.click("item", pod(edited))
		u.click("tab", "YAML")
		u.sees("text", "Read at…")
		u.off("button", "Edit: "+why)
		before := u.yaml()
		u.click("textarea", "YAML of Pod "+pod(edited))
		u.press("Ctrl+E", "Delete", "Ctrl+S")
		testza.AssertEqual(u, before, u.yaml())
		testza.AssertFalse(u, u.client.yaml.Model.Editing())
		testza.AssertLen(u, u.client.m.Clusters["prod"].Writes(), 0)
	}
	// One after the other: the folders of a client are those of its process.
	t.Run("without --allow-writes", func(t *testing.T) {
		u := start(t, uitest.New(t, two()))
		u.click("item", "prod")
		refuses(u, "this preview was started without --allow-writes")
	})
	t.Run("a cluster that is read-only", func(t *testing.T) {
		u, prod := writer(t, two())
		testza.AssertNoError(t, u.client.svc.Settings.Update(func(c *config.Config) {
			yes := true
			c.Clusters = map[string]*config.ClusterPrefs{string(prod.ID): {ReadOnly: &yes}}
		}))
		refuses(u, "cluster prod is read-only in your settings")
	})
}

// TestScreensOfAnEdit keeps pictures of an edit in every state of its banner,
// for a person to look at.
func TestScreensOfAnEdit(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, size := range []struct {
			name          string
			width, height int
			scale         float32
		}{{"1280", 1280, 800, 1}, {"4k", 1920, 1080, 2}} {
			u, prod, _ := editor(t)
			r := u.client
			r.w.SetTheme(th)
			r.resize(size.width, size.height)
			_, err := soft.NewRenderer(r.w, size.scale)
			testza.AssertNoError(t, err)
			shot := func(name string) { r.shot("edit-"+name+"-"+theme+"-"+size.name, size.scale) }
			u.settle()
			shot("typed")
			u.press("Ctrl+Q")
			shot("question")
			u.press("Escape")
			testza.AssertNoError(t, prod.API.Update(pods, edited))
			u.sees("text", "Changed in the cluster while you edited it: …")
			shot("changed")
			u.click("button", "What changed in the cluster")
			shot("theirs")
			u.press("Alt+Enter")
			u.click("button", "Put your changes on top of the version in the cluster")
			shot("mine-full")
		}
	}
}

// Check 29: a label of a Secret is edited, and its data is sent as it is in the
// cluster: the list and the watch only have it blanked.
func TestEditOfASecret(t *testing.T) {
	const secrets = "core.v1.secrets"
	cfg := uitest.Pods(3)
	cfg.Count[secrets] = 3
	u, prod := writer(t, map[string]synthetic.Config{"prod": cfg})
	sent := keepPuts(prod)
	name := prod.API.Name(secrets, 1)
	u.press("Ctrl+K")
	u.types("Secrets")
	u.press("Enter")
	u.click("item", name)
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Secret "+name)
	_, data, ok := strings.Cut(u.yaml(), "\ndata:\n")
	testza.AssertTrue(t, ok)
	line, _, _ := strings.Cut(data, "\n")
	key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
	testza.AssertTrue(t, len(value) > 4)
	u.click("button", "Edit")
	doc := u.client.yaml.Model.Session.Doc
	const labels = "\n  labels:"
	doc.SetCursor(strings.Index(u.yaml(), labels)+len(labels), false)
	u.press("Enter")
	u.types("edited: yes")
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertLen(t, sent.all(), 1)
	testza.AssertContains(t, sent.all()[0], `"edited":"yes"`)
	testza.AssertContains(t, sent.all()[0], `"`+key+`":"`+value+`"`)
}

// Check 53: the cluster becomes read-only in the middle of an edit.
func TestEditOfAClusterThatBecomesReadOnly(t *testing.T) {
	u, prod, _ := editor(t)
	testza.AssertNoError(t, u.client.svc.Settings.Update(func(c *config.Config) {
		yes := true
		c.Clusters = map[string]*config.ClusterPrefs{string(prod.ID): {ReadOnly: &yes}}
	}))
	u.press("Ctrl+S")
	u.sees("text", "It cannot be saved: cluster prod is read-only in your settings")
	u.off("button", "Save")
	testza.AssertContains(t, u.yaml(), sixty)
	testza.AssertLen(t, prod.Writes(), 0)
}
