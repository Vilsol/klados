package prefs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

type store struct{ *config.Layered }

func (s store) Setting(id cluster.ContextID, path string) config.Value {
	return s.Get(string(id), path)
}
func (s store) SaveSetting(id cluster.ContextID, path string, v any) error {
	return s.Set(string(id), path, v)
}
func (s store) ResetSetting(id cluster.ContextID, path string) { _ = s.Reset(string(id), path) }

func page(t *testing.T, file string) (*Model, *config.Config, *int) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	if file != "" {
		path := filepath.Join(xdg.ConfigHome, "klados", "config.json")
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		testza.AssertNoError(t, os.WriteFile(path, []byte(file), 0o600))
	}
	cfg, err := config.LoadDetached()
	testza.AssertNoError(t, err)
	layers, err := config.Layer(cfg, nil)
	testza.AssertNoError(t, err)
	changes := 0
	return New(store{layers}, func() { changes++ }), cfg, &changes
}

func (m *Model) named(t *testing.T, title string) Line {
	t.Helper()
	for _, p := range Pages(m.Of != "") {
		for _, l := range m.Lines(p) {
			if l.Title == title {
				return l
			}
		}
	}
	t.Fatalf("no setting is called %q", title)
	return Line{}
}

// Every setting of the list is one that config.json has, its values are taken as
// that, and what is there is shown as it was typed.
func TestAll_FitsTheConfig(t *testing.T) {
	typed := map[string][2]string{ // what is right, and what is not
		"fontSize": {"18", "9"}, "accentColor": {"#EC4899", "pink"}, "favoriteNamespaces": {"a, b", "A b"}, "displayName": {"Production EU", ""},
		"metrics/prometheusUrl": {"http://prom:9090", "prom:9090"}, "volumeBrowser/image": {"busybox:1", "busy box"}, "volumeBrowser/mountPath": {"/data", "data"},
		"volumeBrowser/activeDeadlineSeconds": {"60", "soon"}, "volumeBrowser/resources": {"cpu=10m/100m, memory=32Mi", "cpu=much"}, "volumeBrowser/nodeSelector": {"a=b, c/d=e", "a"},
		"volumeBrowser/tolerations": {`[{"key":"a"}]`, "[a"}, "startupCluster": {"k0123456789", ""},
		"containerStateColors/creating": {"#010203", "#01020"}, "containerStateColors/starting": {"#010203", "1"}, "containerStateColors/healthy": {"#010203", "g"},
	}
	for _, of := range []cluster.ContextID{"", "k1"} {
		m, cfg, _ := page(t, `{"schemaVersion":1,"startupBehavior":"specific","clusters":{"k1":{"insecureSkipTLSVerify":true}}}`)
		m.For(of)
		for _, p := range Pages(of != "") {
			for _, l := range m.Lines(p) {
				before, err := cfg.Snapshot()
				testza.AssertNoError(t, err)
				if l.Choices != nil {
					for i := range l.Choices {
						testza.AssertNoError(t, m.Choose(l.Setting, i), l.Title)
						testza.AssertEqual(t, i, m.named(t, l.Title).On, l.Title)
					}
					last := l.Choices[len(l.Choices)-1].Value
					if on := (Values(m.value))(l.Path); !reflect.DeepEqual(on, last) && !reflect.DeepEqual(last, l.Default) {
						t.Errorf("%s is %v and not %v", l.Title, on, last)
					}
					if l.Path == "startupBehavior" { // startupCluster is shown with it
						continue
					}
				} else {
					right, ok := typed[l.Path]
					testza.AssertTrue(t, ok, "try "+l.Path+" here too")
					m.Type(l.Setting, right[0])
					m.Left(l.ID())
					testza.AssertEqual(t, right[0], m.named(t, l.Title).Text, l.Title)
					after, err := cfg.Snapshot()
					testza.AssertNoError(t, err)
					testza.AssertFalse(t, reflect.DeepEqual(before, after), l.Title+" does not reach the config")
					if right[1] != "" {
						m.Type(l.Setting, right[1])
						m.Left(l.ID())
						wrong := m.named(t, l.Title)
						testza.AssertEqual(t, right[1], wrong.Text)
						testza.AssertNotEqual(t, "", wrong.Wrong, l.Title)
						held, err := cfg.Snapshot()
						testza.AssertNoError(t, err)
						testza.AssertEqual(t, after, held, "what held goes on to hold")
					}
				}
				m.Reset(l.Setting)
			}
		}
	}
}

func TestModel_SaysWhereAValueComesFrom(t *testing.T) {
	m, cfg, changes := page(t, `{"schemaVersion":1,"theme":"dark","fontSize":14,"volumeBrowser":{"image":"alpine:3.25"},"clusters":{"k1":{"compactRows":true},"k2":{"readOnly":true}}}`)
	l := m.named(t, "Colours")
	testza.AssertEqual(t, []any{2, "From config.json", ""}, []any{l.On, l.From, l.Back})
	testza.AssertEqual(t, "Klados’ own", m.named(t, "Image").From, "config.json has the same")
	testza.AssertEqual(t, "Not set", m.named(t, "Accent colour").From)

	testza.AssertNoError(t, m.Choose(l.Setting, 1))
	l = m.named(t, "Colours")
	testza.AssertEqual(t, []any{1, "Changed here", "Dark"}, []any{l.On, l.From, l.Back})
	testza.AssertEqual(t, "light", cfg.Theme)
	m.Reset(l.Setting)
	testza.AssertEqual(t, "From config.json", m.named(t, "Colours").From)
	testza.AssertEqual(t, "dark", cfg.Theme)
	testza.AssertEqual(t, 2, *changes)
	meta := m.named(t, "Metadata first")
	testza.AssertNoError(t, m.Choose(meta.Setting, 0))
	testza.AssertNoError(t, m.Choose(meta.Setting, 1))
	testza.AssertEqual(t, "Klados’ own", m.named(t, "Metadata first").From)

	size := m.named(t, "Text size").Setting
	m.Step(size, 1)
	testza.AssertEqual(t, 15, cfg.FontSize)
	m.Type(size, "2")
	m.Type(size, "32")
	m.Step(size, 1)
	testza.AssertEqual(t, 32, cfg.FontSize)
	m.Type(size, "")
	testza.AssertEqual(t, 0, cfg.FontSize)
	testza.AssertEqual(t, "", m.named(t, "Text size").Text)
	m.Left(size.ID())
	testza.AssertEqual(t, "16", m.named(t, "Text size").Text)

	m.For("k1")
	l = m.named(t, "Compact rows")
	testza.AssertEqual(t, []any{0, "From config.json", "Off"}, []any{l.On, l.From, l.Else})
	testza.AssertNoError(t, m.Choose(l.Setting, -1))
	l = m.named(t, "Compact rows")
	testza.AssertEqual(t, []any{-1, "Changed here", "On"}, []any{l.On, l.From, l.Back})
	testza.AssertEqual(t, "As for all clusters", m.named(t, "Image").From)
	testza.AssertEqual(t, "alpine:3.25", m.named(t, "Image").Else)

	m.For("k2")
	l = m.named(t, "Read-only")
	testza.AssertNotEqual(t, "", l.Locked)
	testza.AssertNotNil(t, m.Choose(l.Setting, 1))
	testza.AssertTrue(t, cfg.ResolveForCluster("k2").ReadOnly)
}

// The check is on for a cluster that nobody said anything of, and this client can
// only switch it on.
func TestModel_TLSVerification(t *testing.T) {
	m, cfg, _ := page(t, `{"schemaVersion":1,"clusters":{"k1":{"insecureSkipTLSVerify":true}}}`)
	m.For("k2")
	l := m.named(t, "TLS verification")
	testza.AssertEqual(t, []any{"On", "Klados’ own", ""}, []any{l.Choices[l.On].Label, l.From, l.Else})
	testza.AssertContains(t, l.Locked, "Only the desktop app can switch it off")
	testza.AssertNotNil(t, m.Choose(l.Setting, 1))
	testza.AssertEqual(t, map[string]bool{"k1": true}, cfg.SkipsTLSVerify())

	m.For("k1")
	l = m.named(t, "TLS verification")
	testza.AssertEqual(t, []any{"Off", "From config.json", ""}, []any{l.Choices[l.On].Label, l.From, l.Locked})
	testza.AssertNoError(t, m.Choose(l.Setting, 0))
	l = m.named(t, "TLS verification")
	testza.AssertEqual(t, []any{"On", "Changed here", "Off"}, []any{l.Choices[l.On].Label, l.From, l.Back})
	testza.AssertEqual(t, map[string]bool{}, cfg.SkipsTLSVerify())
}

func TestModel_Search(t *testing.T) {
	m, _, _ := page(t, "")
	m.Query = "volume READ"
	var found []string
	for _, l := range m.Lines(General) {
		found = append(found, l.Title)
	}
	testza.AssertEqual(t, []string{"Mount read-only"}, found)
	m.Query = "dark"
	testza.AssertEqual(t, "Colours", m.Lines(Volumes)[0].Title)
	m.Query = "nothing like it"
	testza.AssertLen(t, m.Lines(General), 0)
}
