package services

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/testenv"
)

func skipped(app *AppService) (names []string) {
	names = []string{}
	for _, kc := range app.clusterMgr.ListContexts() {
		if kc.Unverified != "" {
			names = append(names, kc.Name+" by "+string(kc.Unverified))
		}
	}
	slices.Sort(names)
	return names
}

// configFile is config.json as it is on disk.
func configFile(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	testza.AssertNoError(t, json.Unmarshal(configBytes(t), &out))
	return out
}

func configBytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(stateFiles()[0])
	testza.AssertNoError(t, err)
	return data
}

// The one switch for every cluster goes to the clusters it applies to now, and to
// no other, whatever loads at that moment and whatever comes later.
func TestSplitSkipTLSVerify(t *testing.T) {
	kubeconfig := func(name string) string { return multiContextKubeconfig("https://"+name+".invalid:6443", name) }
	exempt := strings.Replace(kubeconfig("lab"), "{server:", "{insecure-skip-tls-verify: true, server:", 1)
	cases := []struct {
		name string
		// cfg is config.json but for kubeconfigPaths, which are always a.yaml and b.yaml.
		cfg string
		// known: klados has loaded both before.
		known bool
		// a and b are the files at the first start, "" for none, and later those
		// that are there afterwards.
		a, b    string
		later   map[string]string
		skipped []string
		notice  []string
	}{
		{name: "the switch was off", cfg: `"schemaVersion":1`, a: kubeconfig("a"), b: kubeconfig("b"), skipped: []string{}},
		{
			name: "on, everything loads", cfg: `"schemaVersion":1,"insecureSkipTLSVerify":true`, a: kubeconfig("a"), b: kubeconfig("b"),
			skipped: []string{"a by settings", "b by settings"}, notice: []string{"does not check the certificate of a, b."},
		},
		{
			name: "on, in a file from before context ids", cfg: `"insecureSkipTLSVerify":true,"clusters":{"a":{"displayName":"A"}}`, a: kubeconfig("a"), b: kubeconfig("b"),
			skipped: []string{"a by settings", "b by settings"}, notice: []string{"does not check the certificate of A, b."},
		},
		{
			name: "a context that comes later is checked", cfg: `"schemaVersion":1,"insecureSkipTLSVerify":true`, a: kubeconfig("a"), b: kubeconfig("b"),
			later: map[string]string{"b.yaml": multiContextKubeconfig("https://b.invalid:6443", "b", "new")}, skipped: []string{"a by settings", "b by settings"},
		},
		{
			name: "a kubeconfig that klados knows did not load", cfg: `"schemaVersion":1,"insecureSkipTLSVerify":true`, known: true, a: kubeconfig("a"), b: "{",
			later: map[string]string{"b.yaml": multiContextKubeconfig("https://b.invalid:6443", "b", "new")}, skipped: []string{"a by settings", "b by settings"},
			notice: []string{"does not check the certificate of a, b (its kubeconfig is not loaded)."},
		},
		{
			name: "one that is not there now", cfg: `"schemaVersion":1,"insecureSkipTLSVerify":true`, known: true, a: kubeconfig("a"), b: "",
			later: map[string]string{"b.yaml": kubeconfig("b")}, skipped: []string{"a by settings", "b by settings"},
		},
		{
			name: "one that klados never read did not load: in doubt the check", cfg: `"schemaVersion":1,"insecureSkipTLSVerify":true`, a: kubeconfig("a"), b: "{",
			later: map[string]string{"b.yaml": kubeconfig("b")}, skipped: []string{"a by settings"},
			notice: []string{"does not check the certificate of a.", "could not be read: ", "b.yaml"},
		},
		{
			name: "the same from before context ids, with settings of its context", cfg: `"insecureSkipTLSVerify":true,"clusters":{"b":{"displayName":"B"}}`, a: kubeconfig("a"), b: "{",
			later: map[string]string{"b.yaml": kubeconfig("b")}, skipped: []string{"a by settings"},
		},
		{
			name: "exempt by its kubeconfig, and one without TLS", cfg: `"schemaVersion":1,"insecureSkipTLSVerify":true`, a: exempt, b: multiContextKubeconfig("http://127.0.0.1:8001", "proxy"),
			later: map[string]string{"a.yaml": kubeconfig("lab")}, skipped: []string{},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("KUBECONFIG", writeFile(t, dir, "none.yaml", "apiVersion: v1\nkind: Config\n"))
			put := func(files map[string]string) {
				for name, text := range files {
					_ = os.Remove(filepath.Join(dir, name))
					if text != "" {
						writeFile(t, dir, name, text)
					}
				}
			}
			start := func(cfg string) *AppService {
				paths, _ := json.Marshal([]string{filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")})
				writeStateFiles(t, `{"kubeconfigPaths":`+string(paths)+","+cfg+"}", "{}")
				app, _ := startApp(t)
				return app
			}
			if c.known {
				put(map[string]string{"a.yaml": kubeconfig("a"), "b.yaml": kubeconfig("b")})
				start(c.cfg[:strings.Index(c.cfg, ",")])
				known, _ := json.Marshal(configFile(t)["knownContexts"])
				c.cfg += `,"knownContexts":` + string(known)
			}
			put(map[string]string{"a.yaml": c.a, "b.yaml": c.b})
			app := start(c.cfg)
			_, there := configFile(t)["insecureSkipTLSVerify"]
			testza.AssertFalse(t, there, "an older klados reads the switch, and must not skip for all")
			said := app.tlsNotice()
			for _, part := range c.notice {
				testza.AssertContains(t, said, part)
			}
			if len(c.skipped) == 0 {
				testza.AssertEqual(t, "", said)
			}

			put(c.later)
			for range 2 { // and the next start changes nothing
				app, _ = startApp(t)
				testza.AssertEqual(t, c.skipped, skipped(app))
				testza.AssertEqual(t, said == "", app.tlsNotice() == "", "it is said until the user has read it")
			}
			testza.AssertNoError(t, (&ClusterService{appService: app}).DismissTLSNotice())
			app, _ = startApp(t)
			testza.AssertEqual(t, "", app.tlsNotice())
			testza.AssertEqual(t, c.skipped, skipped(app))
		})
	}
}

// Whatever write a crash cuts, the next start comes to the same.
func TestSplitSkipTLSVerify_Crash(t *testing.T) {
	setup := func() {
		dir := t.TempDir()
		t.Setenv("KUBECONFIG", writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "a", "b")))
		writeStateFiles(t, `{"insecureSkipTLSVerify":true,"clusters":{"b":{"readOnly":true,"futureSetting":1}}}`, "{}")
	}
	check := func(app *AppService) {
		t.Helper()
		testza.AssertEqual(t, []string{"a by settings", "b by settings"}, skipped(app))
		id, _ := app.clusterMgr.ResolveName("b")
		testza.AssertTrue(t, app.ReadOnly(string(id)))
		testza.AssertContains(t, app.tlsNotice(), " a, b.")
		testza.AssertEqual(t, 1.0, configFile(t)["clusters"].(map[string]any)[string(id)].(map[string]any)["futureSetting"])
	}
	setup()
	writes, _ := crashAt(t, 0, func() { app, _ := startApp(t); check(app) })
	testza.AssertGreater(t, writes, 1)
	for n := 1; n <= writes; n++ {
		setup()
		_, snapshot := crashAt(t, n, func() { startApp(t) })
		restore(t, snapshot)
		app, _ := startApp(t)
		check(app)
	}
}

// A config.json that cannot be written keeps the switch. It holds in this run for
// the clusters of now, and the user hears it again after each start.
func TestSplitSkipTLSVerify_ReadOnlyFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "a")))
	writeStateFiles(t, `{"schemaVersion":1,"insecureSkipTLSVerify":true}`, "{}")
	folder := filepath.Join(xdg.ConfigHome, "klados")
	testza.AssertNoError(t, os.Chmod(folder, 0o500))
	defer func() { _ = os.Chmod(folder, 0o700) }()
	for range 2 {
		app, _ := startApp(t)
		testza.AssertEqual(t, []string{"a by settings"}, skipped(app))
		testza.AssertNotEqual(t, "", app.tlsNotice())
		testza.AssertEqual(t, true, configFile(t)["insecureSkipTLSVerify"])

		// The check can be had back in this run, and there is no more to say. Without it, what cannot be saved is
		// not so.
		id, _ := app.clusterMgr.ResolveName("a")
		for _, on := range []bool{false, true} {
			err := (&ConfigService{config: app.config, appSvc: app}).UpdateClusterSettings(string(id), config.ClusterSettingsPatch{InsecureSkipTLSVerify: config.Optional[bool]{Set: true, Value: &on}})
			testza.AssertNotNil(t, err)
			testza.AssertEqual(t, []string{}, skipped(app))
			testza.AssertEqual(t, "", app.tlsNotice())
		}
	}
}

// The older klados wrote the switch again, or the user did by hand: a cluster
// that has its own setting keeps that.
func TestSplitSkipTLSVerify_Again(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "a", "b")))
	writeStateFiles(t, `{"schemaVersion":1}`, "{}")
	app, _ := startApp(t)
	a, _ := app.clusterMgr.ResolveName("a")
	settings := &ConfigService{config: app.config, appSvc: app}
	set := func(on bool) {
		t.Helper()
		testza.AssertNoError(t, settings.UpdateClusterSettings(string(a), config.ClusterSettingsPatch{InsecureSkipTLSVerify: config.Optional[bool]{Set: true, Value: &on}}))
	}
	set(true)
	testza.AssertEqual(t, []string{"a by settings"}, skipped(app))
	set(false)
	testza.AssertEqual(t, []string{}, skipped(app))
	testza.AssertNoError(t, app.config.Update(func(c *config.Config) { c.InsecureSkipTLSVerify = true }))
	app, _ = startApp(t)
	testza.AssertEqual(t, []string{"b by settings"}, skipped(app))
}

// Settings that are kept under a name never take the check away from a context
// that they are merged into, and a kubeconfig that was removed and added again is
// checked.
func TestSkipTLSVerify_DoesNotComeBy(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"insecureSkipTLSVerify":true,"accentColor":"#112233"}}`, "")
	testza.AssertEqual(t, []string{}, skipped(p.app))
	sum, err := p.app.PreviewParked("prod", p.cID)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"skipped TLS verification"}, sum.Gone)
	testza.AssertNoError(t, p.app.ApplyParked("prod", p.cID))
	p.app.FollowTLSVerify()
	testza.AssertEqual(t, []string{}, skipped(p.app))
	testza.AssertEqual(t, "#112233", p.app.config.ResolveForCluster(p.cID).AccentColor)

	p.setOwn(t, p.cID, &config.ClusterPrefs{InsecureSkipTLSVerify: new(true)})
	p.app.FollowTLSVerify()
	testza.AssertEqual(t, []string{"prod by settings"}, skipped(p.app))
	_, err = p.svc.RemoveKubeconfigPath(p.c)
	testza.AssertNoError(t, err)
	_, err = p.svc.AddKubeconfigPath(p.c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, p.cID, idFrom(t, p.app.clusterMgr, "prod", p.c))
	testza.AssertEqual(t, []string{}, skipped(p.app))
}

// The native client may have the check on where config.json has it off, and that
// holds before its settings lie over it.
func TestSkipTLSVerify_OwnOfTheSession(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Clusters = map[string]*config.ClusterPrefs{}
	sess := &session.Session{Settings: map[string]map[string]json.RawMessage{}}
	for id, own := range map[string]string{"nothing": "", "on": "true", "off": "false", "unset": "null", "broken": "7"} {
		cfg.Clusters[id] = &config.ClusterPrefs{InsecureSkipTLSVerify: new(true)}
		if own != "" {
			sess.Settings[id] = map[string]json.RawMessage{"insecureSkipTLSVerify": json.RawMessage(own)}
		}
	}
	sess.Settings["elsewhere"] = map[string]json.RawMessage{"insecureSkipTLSVerify": json.RawMessage("true")}
	app := &AppService{config: cfg, session: sess}
	testza.AssertEqual(t, []string{"nothing", "on"}, slices.Sorted(maps.Keys(app.skipTLSVerify())))
}

// A second klados comes to the same as the one that has the files, writes nothing of
// it, and follows what the user sets there, with its connections, too.
func TestSkipTLSVerify_SecondKlados(t *testing.T) {
	const old = `{"schemaVersion":1,"insecureSkipTLSVerify":true}`
	id := stateFolders(t, func(string) string { return old }, bare)
	api := clustertest.Serve(t, &drainAPI{evictions: map[string]int{}})
	kubeconfig, err := os.ReadFile(os.Getenv("KUBECONFIG"))
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(os.Getenv("KUBECONFIG"), []byte(strings.Replace(string(kubeconfig), "https://prod.invalid:6443", api.URL(), 1)), 0o600))

	lock, err := ownState() // another klados has begun, and has not come to the switch
	testza.AssertNoError(t, err)
	app := startState(t)
	testza.AssertTrue(t, app.Second())
	app.clusterMgr.QuickMonitorForTest()
	testza.AssertEqual(t, []string{"prod by settings"}, skipped(app))
	said := app.tlsNotice()
	testza.AssertNotEqual(t, "", said)
	testza.AssertEqual(t, old, string(configBytes(t)))
	testza.AssertNoError(t, app.clusterMgr.Connect(t.Context(), id))
	until := func(want cluster.ConnectionStatus) {
		t.Helper()
		testenv.Eventually(t, "the second to be "+want.String(), func() bool {
			now, _ := app.clusterMgr.ConnectionState(id)
			return now == want
		})
	}
	until(cluster.StatusConnected)

	first, err := config.Load()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, first.SplitSkipTLSVerify(config.TLSNotice{Kept: []string{id}}))
	set := func(on bool) {
		t.Helper()
		testza.AssertNoError(t, first.UpdateClusterSettings(id, config.ClusterSettingsPatch{InsecureSkipTLSVerify: config.Optional[bool]{Set: true, Value: &on}}))
	}
	set(false)
	until(cluster.StatusError)
	testza.AssertEqual(t, []string{}, skipped(app))
	set(true)
	until(cluster.StatusConnected)
	testza.AssertEqual(t, []string{"prod by settings"}, skipped(app))
	testza.AssertEqual(t, said, app.tlsNotice())

	// The check that was turned on here is on after the takeover.
	off := false
	testza.AssertNoError(t, (&ConfigService{config: app.config, appSvc: app}).UpdateClusterSettings(id, config.ClusterSettingsPatch{InsecureSkipTLSVerify: config.Optional[bool]{Set: true, Value: &off}}))
	until(cluster.StatusError)
	testza.AssertEqual(t, map[string]bool{id: true}, onFile(t).SkipsTLSVerify(), "none of it is saved")
	lock.Release()
	testenv.Eventually(t, "the second to take over", func() bool { return !app.Second() })
	testza.AssertEqual(t, map[string]bool{}, onFile(t).SkipsTLSVerify())
	_, there := configFile(t)["insecureSkipTLSVerify"]
	testza.AssertFalse(t, there)
}

// The other klados ended before it came to the switch: the one that takes over
// writes what it did itself, for the clusters of then.
func TestSkipTLSVerify_SecondKladosTakesOverTheSwitch(t *testing.T) {
	id := stateFolders(t, func(string) string { return `{"schemaVersion":1,"insecureSkipTLSVerify":true}` }, bare)
	lock, err := ownState()
	testza.AssertNoError(t, err)
	app := startState(t)
	kubeconfig := os.Getenv("KUBECONFIG")
	testza.AssertNoError(t, os.WriteFile(kubeconfig, []byte(multiContextKubeconfig("https://prod.invalid:6443", "prod", "new")), 0o600))
	testenv.Eventually(t, "the new context", func() bool { return len(app.clusterMgr.ListContexts()) == 2 })
	lock.Release()
	testenv.Eventually(t, "the second to take over", func() bool { return !app.Second() })
	testza.AssertEqual(t, []string{"prod by settings"}, skipped(app))
	_, there := configFile(t)["insecureSkipTLSVerify"]
	testza.AssertFalse(t, there)
	testza.AssertEqual(t, map[string]bool{id: true}, onFile(t).SkipsTLSVerify())
}
