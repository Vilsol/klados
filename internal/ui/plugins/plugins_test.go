package plugins

import (
	"context"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// desk is a backend that answers at once, with what the test says.
type desk struct {
	backend.Backend
	now     func(backend.Plugins)
	logins  []*backend.RegistryLogin
	refs    []string
	install func(login *backend.RegistryLogin) (services.PluginAnswer, error)
	answers []bool
}

func (d *desk) LoadsPlugins() bool                                       { return true }
func (d *desk) WatchPlugins(_ context.Context, fn func(backend.Plugins)) { d.now = fn }
func (d *desk) AnswerPlugin(_ context.Context, _ *services.PluginQuestion, yes bool, fn func(services.PluginAnswer, error)) {
	d.answers = append(d.answers, yes)
	fn(services.PluginAnswer{Installed: &services.InstalledPlugin{Name: "a", Version: "2"}}, nil)
}

func (d *desk) InstallPlugin(_ context.Context, from string, login *backend.RegistryLogin, fn func(services.PluginAnswer, error)) {
	d.refs, d.logins = append(d.refs, from), append(d.logins, login)
	fn(d.install(login))
}

func managed(t *testing.T) (*desk, *Manager, *[]string) {
	d, told := &desk{}, &[]string{}
	store := Follow(t.Context(), d, func() {})
	return d, Manage(t.Context(), d, store, Options{Changed: func() {}, Asks: func() {}, Tell: func(_, text, _ string) { *told = append(*told, text) }}), told
}

// A registry that wants a login asks for it once, and what is wrong with it is
// said beside it.
func TestInstallFromARegistryWithALogin(t *testing.T) {
	d, m, told := managed(t)
	d.install = func(login *backend.RegistryLogin) (services.PluginAnswer, error) {
		if login == nil || login.Password != "right" {
			return services.PluginAnswer{}, plugin.ErrAuthRequired
		}
		return services.PluginAnswer{Question: &services.PluginQuestion{Name: "a", Kind: services.QuestionInstall}}, nil
	}
	m.InstallFrom(" ghcr.io/o/a:v1 ")
	testza.AssertEqual(t, "ghcr.io", m.Login.Host)
	testza.AssertEqual(t, "", m.Problem)
	m.Login.User, m.Login.Password = "u", "wrong"
	m.LogIn()
	testza.AssertEqual(t, "ghcr.io did not accept this login.", m.Problem)
	m.Login.Password = "right"
	m.LogIn()
	testza.AssertNil(t, m.Login)
	testza.AssertEqual(t, "oci://ghcr.io/o/a:v1", d.refs[2])
	testza.AssertNotNil(t, m.Question)
	m.Answer(true)
	testza.AssertNil(t, m.Question)
	testza.AssertEqual(t, []bool{true}, d.answers)
	testza.AssertEqual(t, []string{"Installed the plugin a 2"}, *told)
}

func TestStore_EntriesOfWhatRuns(t *testing.T) {
	d, m, _ := managed(t)
	slot := func(id, gvr string, order int) ui.Slot {
		return ui.Slot{Slot: DetailTab, ID: id, GVR: gvr, Order: order}
	}
	d.now(backend.Plugins{List: []plugin.PluginInfo{
		{Name: "b", Status: "active", UI: &ui.Set{Slots: []ui.Slot{slot("late", "core.v1.pods", 300), slot("every", "*", 100)}}},
		{Name: "a", Status: "active", UI: &ui.Set{Slots: []ui.Slot{slot("first", "core.v1.pods", 100), slot("nodes", "core.v1.nodes", 100)}}},
		{Name: "off", Status: "disabled", UI: &ui.Set{Slots: []ui.Slot{slot("x", "core.v1.pods", 1)}}},
	}})
	var ids []string
	for _, e := range m.Store.In(DetailTab, "core.v1.pods") {
		ids = append(ids, e.Plugin+"/"+e.ID)
	}
	testza.AssertEqual(t, []string{"a/first", "b/every", "b/late"}, ids)
	first := m.Store.In(DetailTab, "core.v1.pods")[0]
	testza.AssertTrue(t, m.Store.Has(first))
	d.now(backend.Plugins{})
	testza.AssertFalse(t, m.Store.Has(first))
}

// What went well goes by itself, and what did not stays until it was seen.
func TestStore_Operations(t *testing.T) {
	d, m, _ := managed(t)
	now := time.Now()
	d.now(backend.Plugins{Operations: []services.Operation{
		{ID: "runs", Status: services.ActionRunning}, {ID: "just", Status: services.ActionDone, Ended: now.Add(-4 * time.Second)},
		{ID: "long", Status: services.ActionDone, Ended: now.Add(-time.Minute)}, {ID: "bad", Status: services.ActionFailed, Ended: now.Add(-time.Minute)},
	}})
	ids := func(seen map[string]bool) (out []string, wake time.Duration) {
		ops, wake := m.Store.Operations(now, seen)
		for _, op := range ops {
			out = append(out, op.ID)
		}
		return out, wake
	}
	shown, wake := ids(nil)
	testza.AssertEqual(t, []string{"runs", "just", "bad"}, shown)
	testza.AssertEqual(t, 6*time.Second, wake)
	shown, _ = ids(map[string]bool{"bad": true})
	testza.AssertEqual(t, []string{"runs", "just"}, shown)
}
