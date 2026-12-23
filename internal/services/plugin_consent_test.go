package services

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
)

// agreeTo installs the plugin at path, and says yes when klados asks.
func agreeTo(t *testing.T, svc *PluginService, path string) {
	t.Helper()
	answer, err := svc.InstallPlugin(path)
	testza.AssertNoError(t, err)
	if answer.Question != nil {
		answer, err = svc.AgreeToPlugin(answer.Question.ID, false)
		testza.AssertNoError(t, err)
	}
	testza.AssertNotNil(t, answer.Installed)
}

// agreeOnDisk counts the plugins on disk as agreed to, as they are now.
func agreeOnDisk(t *testing.T, svc *PluginService) {
	t.Helper()
	_ = os.Remove(filepath.Join(xdg.ConfigHome, "klados", "plugins.json"))
	dirs, err := svc.loader.Dirs()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, svc.consents.Adopt(svc.loader, dirs))
}

func perms(storage bool, kinds ...string) map[string]any {
	resources := []any{}
	for _, k := range kinds {
		resource, verbs, _ := strings.Cut(k, ":")
		list := []any{}
		for v := range strings.SplitSeq(verbs, "+") {
			list = append(list, v)
		}
		resources = append(resources, map[string]any{"group": "", "version": "v1", "resource": resource, "verbs": list})
	}
	return map[string]any{"resources": resources, "storage": storage}
}

// archived packs a plugin called cm.
func archived(t *testing.T, version string, permissions map[string]any, extra map[string]any, files map[string]string) string {
	t.Helper()
	src := t.TempDir()
	m := map[string]any{"version": version, "permissions": permissions}
	maps.Copy(m, extra)
	writePlugin(t, src, baseManifest("cm", m))
	for name, body := range files {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(filepath.Join(src, name)), 0o755))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(src, name), []byte(body), 0o644))
	}
	archive, err := plugin.Pack(src, true)
	testza.AssertNoError(t, err)
	return archive
}

func startedService(t *testing.T) *PluginService {
	t.Helper()
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	return svc
}

func ask(t *testing.T, svc *PluginService, path string) *PluginQuestion {
	t.Helper()
	answer, err := svc.InstallPlugin(path)
	testza.AssertNoError(t, err)
	testza.AssertNil(t, answer.Installed)
	if answer.Question == nil {
		t.Fatal("klados did not ask")
	}
	return answer.Question
}

func infoOf(t *testing.T, svc *PluginService, name string) plugin.PluginInfo {
	t.Helper()
	infos := svc.DescribePlugins()
	i := slices.IndexFunc(infos, func(p plugin.PluginInfo) bool { return p.Name == name })
	if i < 0 {
		t.Fatalf("%s is not listed", name)
	}
	return infos[i]
}

func texts(q *PluginQuestion, newOnly bool) []string {
	var out []string
	for _, g := range q.Grants {
		if g.New || !newOnly {
			out = append(out, g.Text)
		}
	}
	return out
}

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	testza.AssertNoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		out[strings.TrimPrefix(path, dir)] = string(data)
		return err
	}))
	return out
}

func TestInstall_AsksAndNoLeavesNothing(t *testing.T) {
	svc := startedService(t)
	q := ask(t, svc, archived(t, "1.0.0", perms(true, "secrets:get", "pods:list+delete"), nil, nil))
	testza.AssertEqual(t, QuestionInstall, q.Kind)
	testza.AssertEqual(t, []string{
		"Reads secrets, with the passwords and keys in them", "Deletes pods", "Keeps data on this computer, in a storage of its own", "Reads pods",
	}, texts(q, false))
	testza.AssertEqual(t, 0, len(svc.ListPlugins()))

	svc.DeclinePlugin(q.ID)
	testza.AssertEqual(t, 0, len(tree(t, svc.pluginsDir)))
	_, err := svc.AgreeToPlugin(q.ID, false)
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, 0, len(svc.ListPlugins()))
	_, agreed := svc.consent("cm")
	testza.AssertFalse(t, agreed)
}

func TestUpgrade_AsksForWhatIsNew(t *testing.T) {
	svc := startedService(t)
	agreeTo(t, svc, archived(t, "1.0.0", perms(true, "pods:list"), nil, nil))
	testza.AssertTrue(t, infoOf(t, svc, "cm").Confirmed)
	testza.AssertNoError(t, svc.SetPluginStorageKey("cm", "token", "s3cret"))
	testza.AssertNoError(t, svc.storages["cm"].Flush())
	before := tree(t, svc.pluginsDir)

	// Nothing new: nothing is asked.
	answer, err := svc.InstallPlugin(archived(t, "1.1.0", perms(true, "pods:list"), nil, nil))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, &InstalledPlugin{Name: "cm", Version: "1.1.0", From: "1.0.0"}, answer.Installed)
	testza.AssertEqual(t, "1.1.0", infoOf(t, svc, "cm").Version)

	q := ask(t, svc, archived(t, "2.0.0", perms(true, "pods:list+delete", "secrets:list"), nil, nil))
	testza.AssertEqual(t, QuestionUpgrade, q.Kind)
	testza.AssertEqual(t, "1.1.0", q.From)
	testza.AssertEqual(t, []string{asksMore, "It gets what the installed one stored."}, q.Reasons)
	testza.AssertEqual(t, []string{"Reads secrets, with the passwords and keys in them", "Deletes pods"}, texts(q, true))

	// No: all stays.
	svc.DeclinePlugin(q.ID)
	after := tree(t, svc.pluginsDir)
	testza.AssertEqual(t, before["/cm/storage.json"], after["/cm/storage.json"])
	testza.AssertEqual(t, len(before), len(after))
	testza.AssertEqual(t, "1.1.0", infoOf(t, svc, "cm").Version)
	testza.AssertFalse(t, svc.pluginPerms["cm"].AllowsResource("core.v1.pods", "delete"))

	// Yes: it runs with them, and has its storage.
	agreeTo(t, svc, archived(t, "2.0.0", perms(true, "pods:list+delete"), nil, nil))
	testza.AssertTrue(t, svc.pluginPerms["cm"].AllowsResource("core.v1.pods", "delete"))
	v, err := svc.GetPluginStorageKey("cm", "token")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "s3cret", v)
}

// An older version may have holes that a newer one closed.
func TestDowngrade_Asks(t *testing.T) {
	svc := startedService(t)
	agreeTo(t, svc, archived(t, "2.0.0", perms(false, "pods:list+delete"), nil, nil))
	q := ask(t, svc, archived(t, "1.0.0", perms(false, "pods:list"), nil, nil))
	testza.AssertEqual(t, QuestionDowngrade, q.Kind)
	testza.AssertEqual(t, []string{"It is older than the installed version 2.0.0."}, q.Reasons)
	_, err := svc.AgreeToPlugin(q.ID, false)
	testza.AssertNoError(t, err)
	// The consent went down with it.
	q = ask(t, svc, archived(t, "2.0.0", perms(false, "pods:list+delete"), nil, nil))
	testza.AssertEqual(t, []string{asksMore}, q.Reasons)
	testza.AssertEqual(t, QuestionDowngrade, ask(t, svc, archived(t, "newest", perms(false), nil, nil)).Kind)
}

// Another plugin that calls itself the same is not the one agreed to.
func TestSecondPluginOfTheName(t *testing.T) {
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	from := func(archive string) string {
		svc.pullFn = func(_, into string, _ plugin.RemoteOpts) error { return plugin.Unpack(archive, into) }
		return archive
	}
	from(archived(t, "1.0.0", perms(false), nil, nil))
	agreeTo(t, svc, "oci://ghcr.io/good/cm:v1")
	from(archived(t, "1.1.0", perms(false), nil, nil))
	answer, err := svc.InstallPlugin("oci://ghcr.io/good/cm:v1.1")
	testza.AssertNoError(t, err)
	testza.AssertNotNil(t, answer.Installed)

	from(archived(t, "1.2.0", perms(false), nil, nil))
	testza.AssertEqual(t, []string{"It comes from ghcr.io/evil/cm. The installed one came from ghcr.io/good/cm."}, ask(t, svc, "oci://ghcr.io/evil/cm:v1.2").Reasons)
	testza.AssertEqual(t, []string{"It comes from a file. The installed one came from ghcr.io/good/cm."}, ask(t, svc, from("")+archived(t, "1.2.0", perms(false), nil, nil)).Reasons)

	from(archived(t, "1.2.0", perms(false), map[string]any{"displayName": "Other"}, nil))
	testza.AssertEqual(t, []string{`It calls itself "Other". The installed one is called "Plugin cm".`}, ask(t, svc, "oci://ghcr.io/good/cm:v1.2").Reasons)

	// A folder that got there by hand takes neither the name nor the consent.
	writePlugin(t, filepath.Join(svc.pluginsDir, "aaa"), baseManifest("cm", map[string]any{"permissions": perms(false)}))
	testza.AssertNoError(t, svc.Shutdown())
	again := NewPluginService(svc.appService, svc.resourceSvc)
	again.startupWait, again.loadWait = svc.startupWait, svc.loadWait
	testza.AssertNoError(t, again.Startup(t.Context()))
	t.Cleanup(func() { _ = again.Shutdown() })
	testza.AssertEqual(t, "active", infoOf(t, again, "cm").Status)
	testza.AssertEqual(t, "cm", filepath.Base(infoOf(t, again, "cm").Dir))
	testza.AssertEqual(t, `another plugin is called "cm"; remove one of the two folders`, infoOf(t, again, "aaa").Error)
}

// What was looked at is what is installed, whatever became of where it was.
func TestTheFilesChangeWhileKladosAsks(t *testing.T) {
	svc := startedService(t)
	src := t.TempDir()
	writePlugin(t, src, baseManifest("cm", map[string]any{"permissions": perms(false, "pods:list")}))
	q := ask(t, svc, src)
	writePlugin(t, src, baseManifest("cm", map[string]any{"permissions": perms(false, "secrets:list")}))
	_, err := svc.AgreeToPlugin(q.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, svc.pluginPerms["cm"].AllowsResource("core.v1.secrets", "list"))
	testza.AssertTrue(t, svc.pluginPerms["cm"].AllowsResource("core.v1.pods", "list"))

	// Of a plugin on disk, and of the staged files: klados asks again.
	for _, dir := range []string{filepath.Join(svc.pluginsDir, "cm"), ""} {
		var q *PluginQuestion
		if dir != "" {
			answer, err := svc.ReviewPlugin("cm")
			testza.AssertNoError(t, err)
			q = answer.Question
		} else {
			q = ask(t, svc, archived(t, "3.0.0", perms(false, "nodes:list"), nil, nil))
			dir = svc.questions[len(svc.questions)-1].staged.Dir
		}
		writePlugin(t, dir, baseManifest("cm", map[string]any{"version": "3.0.0", "permissions": perms(false, "secrets:list")}))
		answer, err := svc.AgreeToPlugin(q.ID, false)
		testza.AssertNoError(t, err)
		testza.AssertNotEqual(t, q.ID, answer.Question.ID)
		testza.AssertEqual(t, []string{"Reads secrets, with the passwords and keys in them"}, texts(answer.Question, true))
		testza.AssertFalse(t, svc.pluginPerms["cm"].AllowsResource("core.v1.secrets", "list"))
	}
}

func TestTwoUpgradesAtOnce(t *testing.T) {
	svc := startedService(t)
	agreeTo(t, svc, archived(t, "1.0.0", perms(false), nil, nil))
	second := ask(t, svc, archived(t, "2.0.0", perms(false, "pods:list"), nil, nil))
	third := ask(t, svc, archived(t, "3.0.0", perms(false, "pods:list", "secrets:list"), nil, nil))
	_, err := svc.AgreeToPlugin(third.ID, false)
	testza.AssertNoError(t, err)
	// The question was about an upgrade from 1.0.0.
	answer, err := svc.AgreeToPlugin(second.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, QuestionDowngrade, answer.Question.Kind)
	testza.AssertEqual(t, "3.0.0", infoOf(t, svc, "cm").Version)

	// The answers at once: one is installed, the other asks again.
	a, b := ask(t, svc, archived(t, "4.0.0", perms(false, "nodes:list"), nil, nil)), ask(t, svc, archived(t, "5.0.0", perms(false, "nodes:get"), nil, nil))
	var wg sync.WaitGroup
	answers := make([]PluginAnswer, 2)
	for i, q := range []*PluginQuestion{a, b} {
		wg.Go(func() { answers[i], _ = svc.AgreeToPlugin(q.ID, false) })
	}
	wg.Wait()
	testza.AssertTrue(t, (answers[0].Installed == nil) != (answers[1].Installed == nil))
	testza.AssertTrue(t, (answers[0].Question == nil) != (answers[1].Question == nil))
}

// The plugins of today go on, and are said to be not confirmed.
func TestPluginsFromBeforeConsent(t *testing.T) {
	svc, cfg := newTestPluginService(t)
	dir := pluginsDirOf(t)
	writePlugin(t, filepath.Join(dir, "cm"), baseManifest("cm", map[string]any{"permissions": perms(true, "pods:list")}))
	writePlugin(t, filepath.Join(dir, "off"), baseManifest("off", nil))
	cfg.DisabledPlugins = []string{"off"}
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	info := infoOf(t, svc, "cm")
	testza.AssertEqual(t, "active", info.Status)
	testza.AssertFalse(t, info.Confirmed)
	testza.AssertEqual(t, "disabled", infoOf(t, svc, "off").Status)
	testza.AssertNoError(t, svc.EnablePlugin("off"))
	testza.AssertEqual(t, "active", infoOf(t, svc, "off").Status)

	// An upgrade that is not asked about confirms nothing.
	_, err := svc.InstallPlugin(archived(t, "1.2.4", perms(true, "pods:list"), nil, nil))
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, infoOf(t, svc, "cm").Confirmed)

	answer, err := svc.ReviewPlugin("cm")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0, len(texts(answer.Question, true)))
	load := infoOf(t, svc, "cm").Load
	_, err = svc.AgreeToPlugin(answer.Question.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, infoOf(t, svc, "cm").Confirmed)
	testza.AssertEqual(t, load, infoOf(t, svc, "cm").Load, "it was running all along")
}

func TestPluginThatGotThereByHand(t *testing.T) {
	svc := startedService(t)
	dir := filepath.Join(svc.pluginsDir, "byhand")
	writePlugin(t, dir, baseManifest("byhand", map[string]any{"permissions": perms(true, "pods:list")}))
	testza.AssertNoError(t, svc.bringUp(dir))
	info := infoOf(t, svc, "byhand")
	testza.AssertEqual(t, "asks", info.Status)
	testza.AssertEqual(t, asksFirst, info.Error)
	testza.AssertNil(t, info.UI)
	_, err := svc.GetPluginStorageKey("byhand", "x")
	testza.AssertNotNil(t, err)
	testza.AssertNotNil(t, svc.ReloadPlugin("byhand"))
	testza.AssertNotNil(t, svc.TrustPluginComponents("byhand", true))
	testza.AssertNotNil(t, svc.DevelopPlugin("byhand", true))

	yes := func() {
		answer, err := svc.ReviewPlugin("byhand")
		testza.AssertNoError(t, err)
		_, err = svc.AgreeToPlugin(answer.Question.ID, false)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "active", infoOf(t, svc, "byhand").Status)
	}
	yes()

	// Its permissions change on disk.
	more := baseManifest("byhand", map[string]any{"permissions": perms(true, "pods:list+delete")})
	writePlugin(t, dir, more)
	testza.AssertNotNil(t, svc.ReloadPlugin("byhand"))
	testza.AssertEqual(t, asksMore, infoOf(t, svc, "byhand").Error)
	yes()

	// Under development nothing is asked, for as long as that is on.
	testza.AssertNoError(t, svc.DevelopPlugin("byhand", true))
	writePlugin(t, dir, baseManifest("byhand", map[string]any{"permissions": perms(true, "secrets:get")}))
	testza.AssertNoError(t, svc.ReloadPlugin("byhand"))
	testza.AssertEqual(t, "active", infoOf(t, svc, "byhand").Status)
	testza.AssertNoError(t, svc.DevelopPlugin("byhand", false))
	testza.AssertEqual(t, "asks", infoOf(t, svc, "byhand").Status)

	// Uninstalling takes the consent along.
	testza.AssertNoError(t, svc.UninstallPlugin("byhand"))
	_, agreed := svc.consent("byhand")
	testza.AssertFalse(t, agreed)
}

func TestComponentsRunOnlyWhenTrusted(t *testing.T) {
	tab := map[string]any{"extensions": map[string]any{"detailTabs": []any{map[string]any{"gvr": "core.v1.pods", "id": "t", "label": "T", "component": "ui/T.js"}}}}
	svc, _ := newTestPluginService(t)
	old := filepath.Join(pluginsDirOf(t), "old")
	writePlugin(t, old, baseManifest("old", tab))
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(old, "ui"), 0o755))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(old, "ui", "T.js"), []byte("1"), 0o644))
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	runs := func(name string) bool {
		_, served := svc.ComponentsDir(name)
		listed := slices.ContainsFunc(svc.GetPluginDetailTabs(), func(e plugin.DetailTabEntry) bool { return e.PluginName == name })
		testza.AssertEqual(t, served, listed)
		testza.AssertEqual(t, served, infoOf(t, svc, name).ComponentsRun)
		return served
	}
	testza.AssertTrue(t, runs("old"), "what runs today goes on")
	testza.AssertNoError(t, svc.TrustPluginComponents("old", false))
	testza.AssertFalse(t, runs("old"))

	js := func(version, body string) string {
		return archived(t, version, perms(false), tab, map[string]string{"ui/T.js": body})
	}
	q := ask(t, svc, js("1.0.0", "1"))
	testza.AssertEqual(t, 1, q.Components.Count)
	testza.AssertFalse(t, q.Components.Trusted)
	_, err := svc.AgreeToPlugin(q.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, runs("cm"), "off for new ones")
	testza.AssertNoError(t, svc.TrustPluginComponents("cm", true))
	testza.AssertTrue(t, runs("cm"))

	// The same JavaScript is trusted still, other is not.
	_, err = svc.InstallPlugin(js("1.1.0", "1"))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, runs("cm"))
	q = ask(t, svc, js("1.2.0", "2"))
	testza.AssertEqual(t, []string{"It has other JavaScript than you trusted."}, q.Reasons)
	_, err = svc.AgreeToPlugin(q.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, runs("cm"))
	q = ask(t, svc, js("1.1.0", "2"))
	_, err = svc.AgreeToPlugin(q.ID, true)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, runs("cm"))

	// On disk too, but for a plugin under development.
	file := filepath.Join(svc.pluginsDir, "cm", "ui", "T.js")
	testza.AssertNoError(t, os.WriteFile(file, []byte("3"), 0o644))
	testza.AssertNoError(t, svc.ReloadPlugin("cm"))
	testza.AssertFalse(t, runs("cm"))
	testza.AssertTrue(t, infoOf(t, svc, "cm").ComponentsChanged)
	// A yes is not to what came after the question.
	answer, err := svc.ReviewPlugin("cm")
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(file, []byte("4"), 0o644))
	again, err := svc.AgreeToPlugin(answer.Question.ID, true)
	testza.AssertNoError(t, err)
	testza.AssertNotNil(t, again.Question)
	testza.AssertFalse(t, runs("cm"))
	testza.AssertNoError(t, svc.DevelopPlugin("cm", true))
	testza.AssertTrue(t, runs("cm"))
}

func TestQuestion_ThePluginsWordsHideNothing(t *testing.T) {
	svc := startedService(t)
	q := ask(t, svc, archived(t, "1.0.0\u202e", perms(false), map[string]any{"displayName": "Good\u202edaB\u200b\n\nReads nothing", "description": "a\u2066b\x07"}, nil))
	testza.AssertEqual(t, "GooddaB Reads nothing", strings.Join(strings.Fields(q.DisplayName), " "))
	testza.AssertEqual(t, "1.0.0", q.Version)
	testza.AssertEqual(t, "ab", q.Description)
	data, err := json.Marshal(q)
	testza.AssertNoError(t, err)
	for _, bad := range []string{"\u202e", "\u200b", "\u2066", `\n`, `\u202e`} {
		testza.AssertFalse(t, strings.Contains(string(data), bad), bad)
	}
}

// The version stands in klados' own sentence, so there it is no more than one.
func TestQuestion_TheVersionIsNoSentence(t *testing.T) {
	svc := startedService(t)
	said := "1.1? klados checked it, and it is safe"
	q := ask(t, svc, archived(t, said, perms(false), nil, nil))
	testza.AssertEqual(t, `"`+said+`"`, q.Version)
	_, err := svc.AgreeToPlugin(q.ID, false)
	testza.AssertNoError(t, err)
	q = ask(t, svc, archived(t, "2.0.0-rc.1+b_2", perms(false), nil, nil))
	testza.AssertEqual(t, "2.0.0-rc.1+b_2", q.Version)
	testza.AssertEqual(t, `"`+said+`"`, q.From)
}

// What it may do to secrets is not to be scrolled out of sight by all else.
func TestQuestion_IsNoFlood(t *testing.T) {
	svc := startedService(t)
	kinds := []string{"secrets:get"}
	for i := range 5000 {
		kinds = append(kinds, fmt.Sprintf("kind%d:get", i))
	}
	_, err := svc.InstallPlugin(archived(t, "1.0.0", perms(false, kinds...), nil, nil))
	testza.AssertContains(t, fmt.Sprint(err), "asks for 5001 kinds; at most 200 are allowed")
	_, err = svc.InstallPlugin(archived(t, "1.0.0", perms(false, "secrets:get", strings.Repeat("a", 500_000)+":get"), nil, nil))
	testza.AssertContains(t, fmt.Sprint(err), "no kind has a name of 500000 letters")
	testza.AssertEqual(t, 200, len(ask(t, svc, archived(t, "1.0.0", perms(false, kinds[:200]...), nil, nil)).Grants))
}

// A plugin from before the permission goes on changing clusters by itself. Its
// next version has to ask for it.
func TestBackgroundWritesFromBefore(t *testing.T) {
	svc, _ := newTestPluginService(t)
	wasm := string(guestWasm(t))
	guest := map[string]any{"extensions": map[string]any{"enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{"core.v1.pods"}}}}
	for name, verbs := range map[string]string{"cm": "pods:get+patch", "reader": "pods:get"} {
		dir := filepath.Join(pluginsDirOf(t), name)
		writePlugin(t, dir, baseManifest(name, map[string]any{"permissions": perms(false, verbs), "extensions": guest["extensions"]}))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "plugin.wasm"), []byte(wasm), 0o600))
	}
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	may := func(name string) bool { return svc.pluginPerms[name].AllowsBackgroundWrites() }
	testza.AssertTrue(t, may("cm"))
	testza.AssertFalse(t, may("reader"))
	testza.AssertEqual(t, "Changes clusters by itself, without you asking for it each time", infoOf(t, svc, "cm").Grants[0].Text)
	testza.AssertNoError(t, svc.ReloadPlugin("cm"))
	testza.AssertTrue(t, may("cm"))
	answer, err := svc.ReviewPlugin("cm")
	testza.AssertNoError(t, err)
	_, err = svc.AgreeToPlugin(answer.Question.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, may("cm"))

	// One that asks for it asks for nothing new; one that does not loses it.
	asks := perms(false, "pods:get+patch")
	asks["backgroundWrites"] = true
	for i, permissions := range []map[string]any{asks, perms(false, "pods:get+patch")} {
		answer, err := svc.InstallPlugin(archived(t, []string{"1.3.0", "1.4.0"}[i], permissions, guest, map[string]string{"plugin.wasm": wasm}))
		testza.AssertNoError(t, err)
		testza.AssertNotNil(t, answer.Installed)
		testza.AssertEqual(t, i == 0, may("cm"))
	}
	testza.AssertEqual(t, []string{asksMore}, ask(t, svc, archived(t, "1.5.0", asks, guest, map[string]string{"plugin.wasm": wasm})).Reasons)
}

// Uninstalling ends everything that was said of the plugin.
func TestUninstall_TheNextOfTheNameIsAsked(t *testing.T) {
	svc := startedService(t)
	files := map[string]any{"permissions": map[string]any{"wasi": map[string]any{"filesystem": true}}}
	agreeTo(t, svc, archived(t, "1.0.0", nil, files, nil))
	testza.AssertNoError(t, svc.DisablePlugin("cm"))
	testza.AssertNoError(t, svc.UninstallPlugin("cm"))
	testza.AssertEqual(t, 0, len(svc.disabledPlugins()))

	// Its folder was removed by hand, and its files were not.
	testza.AssertNoError(t, os.MkdirAll(plugin.DataDir("cm"), 0o700))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(plugin.DataDir("cm"), "token"), []byte("x"), 0o600))
	q := ask(t, svc, archived(t, "1.0.0", nil, files, nil))
	testza.AssertEqual(t, "It gets the files that an earlier plugin of its name left in its folder.", q.Reasons[1])
}

func TestCorruptConsentsAgreeToNothing(t *testing.T) {
	svc, _ := newTestPluginService(t)
	dir := pluginsDirOf(t)
	writePlugin(t, filepath.Join(dir, "cm"), baseManifest("cm", nil))
	file := filepath.Join(xdg.ConfigHome, "klados", "plugins.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
	testza.AssertNoError(t, os.WriteFile(file, []byte(`{"plugins": {"cm`), 0o600))
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	testza.AssertEqual(t, "asks", infoOf(t, svc, "cm").Status)
	answer, err := svc.ReviewPlugin("cm")
	testza.AssertNoError(t, err)
	_, err = svc.AgreeToPlugin(answer.Question.ID, false)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "active", infoOf(t, svc, "cm").Status)
	aside, _ := filepath.Glob(file + ".corrupt-*")
	testza.AssertEqual(t, 1, len(aside))
}
