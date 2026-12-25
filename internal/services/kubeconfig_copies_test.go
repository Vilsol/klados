package services

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

const (
	deletesCopy = "Klados forgets prod, with its settings and saved port-forwards. Klados' own copy of the file, with its credentials, is deleted. The file that you imported it from is not touched."
	forgetsProd = "Klados forgets prod, with its settings and saved port-forwards. "
	usedByOther = forgetsProd + "Klados' own copy of the file is kept, as another klados uses it: "
)

// startImports is a klados with its files in a sandbox, and with loadedBy its config.
func startImports(t *testing.T, loadedBy func() (*config.Config, error), listed ...string) (*AppService, *ClusterService) {
	t.Helper()
	paths, err := json.Marshal(slices.Concat([]string{}, listed))
	testza.AssertNoError(t, err)
	writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":`+string(paths)+`}`, `{"schemaVersion":1}`)
	t.Setenv("KUBECONFIG", writeFile(t, t.TempDir(), "unrelated.yaml", importableKubeconfig("unrelated", "u", "https://u.invalid:6443")))
	cfg, err := loadedBy()
	testza.AssertNoError(t, err)
	return startOver(t, cfg, sessiontest.Load(t))
}

// importProd imports a kubeconfig, and gives the path of klados' copy.
func importProd(t *testing.T, svc *ClusterService) string {
	t.Helper()
	_, err := svc.ImportKubeconfigContent(importableKubeconfig("prod", "c", "https://p.invalid:6443"))
	testza.AssertNoError(t, err)
	kc, ok := svc.manager().LookupContext(contextID(t, svc, "prod"))
	testza.AssertTrue(t, ok)
	return kc.SourcePath
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func listedOnDisk(t *testing.T) (listed []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(xdg.ConfigHome, "klados", "config.json"))
	testza.AssertNoError(t, err)
	var cfg config.Config
	testza.AssertNoError(t, json.Unmarshal(data, &cfg))
	return cfg.KubeconfigPaths
}

func TestForget_DeletesTheCopyThatKladosMade(t *testing.T) {
	_, svc := startImports(t, config.Load)
	path := importProd(t, svc)
	testza.AssertEqual(t, []string{path}, listedOnDisk(t))
	testza.AssertEqual(t, deletesCopy, svc.PreviewKubeconfigRemoval(path))
	testza.AssertTrue(t, there(path), "asking deletes nothing")

	contexts, err := svc.RemoveKubeconfigPath(path)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, contexts, 1)
	testza.AssertFalse(t, there(path))
	testza.AssertLen(t, listedOnDisk(t), 0)
	testza.AssertLen(t, svc.ListKubeconfigIssues().Left, 0)
}

// A file that is not klados' stays, also one, or a link, that somebody put into its folder.
func TestForget_KeepsTheFilesOfTheUser(t *testing.T) {
	_, svc := startImports(t, config.Load)
	folder := filepath.Dir(importProd(t, svc))
	dir := t.TempDir()
	content := func(name string) string { return importableKubeconfig(name, name, "https://"+name+".invalid:6443") }
	real := writeFile(t, dir, "real.yaml", content("linked"))
	link := filepath.Join(folder, "0123abcd.yaml")
	testza.AssertNoError(t, os.Symlink(real, link))
	for name, path := range map[string]string{
		"work":   writeFile(t, dir, "0123abcd.yaml", content("work")),
		"mine":   writeFile(t, folder, "mine.yaml", content("mine")),
		"linked": link,
	} {
		_, err := svc.AddKubeconfigPath(path)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "Klados forgets "+name+", with its settings and saved port-forwards. The file is kept: "+path, svc.PreviewKubeconfigRemoval(path))
		_, err = svc.RemoveKubeconfigPath(path)
		testza.AssertNoError(t, err)
		testza.AssertTrue(t, there(path), name)
		_, match := svc.manager().ResolveName(name)
		testza.AssertEqual(t, cluster.NameUnknown, match)
	}
	testza.AssertTrue(t, there(real))
	testza.AssertLen(t, svc.ListKubeconfigIssues().Left, 0, "and none of them is told as one of klados'")
}

// A copy that is listed under another path too, by the user or by $KUBECONFIG, goes with the
// last of them.
func TestForget_KeepsACopyThatIsListedTwice(t *testing.T) {
	_, svc := startImports(t, config.Load)
	path := importProd(t, svc)
	link := filepath.Join(t.TempDir(), "link.yaml")
	testza.AssertNoError(t, os.Symlink(path, link))
	_, err := svc.AddKubeconfigPath(link)
	testza.AssertNoError(t, err)

	forget := func() {
		t.Helper()
		testza.AssertEqual(t, "Klados also reads this kubeconfig by another path, so its clusters stay in the list. The file is kept: "+path, svc.PreviewKubeconfigRemoval(path))
		_, err := svc.RemoveKubeconfigPath(path)
		testza.AssertNoError(t, err)
		testza.AssertTrue(t, there(path))
		contextID(t, svc, "prod")
	}
	forget()

	_, err = svc.AddKubeconfigPath(path)
	testza.AssertNoError(t, err)
	_, err = svc.RemoveKubeconfigPath(link)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, there(link))
	t.Setenv("KUBECONFIG", link)
	forget()
	testza.AssertLen(t, svc.ListKubeconfigIssues().Left, 0)

	t.Setenv("KUBECONFIG", path)
	_, err = svc.RemoveKubeconfigPath(path)
	testza.AssertNotNil(t, err)
	testza.AssertTrue(t, there(path))
}

// A klados that does not save config.json deletes no copy that the one that does lists, nor
// one of the two clients what the other lists.
func TestForget_KeepsACopyThatAnotherKladosLists(t *testing.T) {
	_, first := startImports(t, config.Load)
	path := importProd(t, first)
	kept := func(svc *ClusterService) {
		t.Helper()
		testza.AssertEqual(t, usedByOther+path, svc.PreviewKubeconfigRemoval(path))
		contexts, err := svc.RemoveKubeconfigPath(path)
		testza.AssertNoError(t, err)
		testza.AssertLen(t, contexts, 1)
		testza.AssertTrue(t, there(path))
		testza.AssertLen(t, svc.ListKubeconfigIssues().Left, 0)
		testza.AssertNotNil(t, svc.DeleteKubeconfigCopy(path))
		testza.AssertTrue(t, there(path))
	}
	t.Run("a second klados", func(t *testing.T) {
		cfg, err := config.LoadSecond()
		testza.AssertNoError(t, err)
		_, svc := startOver(t, cfg, sessiontest.New(t))
		kept(svc)
		testza.AssertEqual(t, []string{path}, listedOnDisk(t))
	})
	t.Run("the native client", func(t *testing.T) {
		cfg, err := config.LoadDetached()
		testza.AssertNoError(t, err)
		app, svc := startOver(t, cfg, sessiontest.New(t))
		app.KeepKubeconfigs(func([]string) error { return nil })
		kept(svc)
		testza.AssertEqual(t, []string{path}, listedOnDisk(t))
	})
	native := filepath.Join(xdg.StateHome, "klados", "session-native.json")
	for name, text := range map[string]string{
		"the native client has it":           `{"kubeconfigPaths":["` + path + `"]}`,
		"the native client has a wrong file": `{`,
	} {
		t.Run(name, func(t *testing.T) {
			testza.AssertNoError(t, os.WriteFile(native, []byte(text), 0o600))
			defer func() { _ = os.Remove(native) }()
			kept(first)
			_, err := first.AddKubeconfigPath(path)
			testza.AssertNoError(t, err)
		})
	}
	_, err := first.RemoveKubeconfigPath(path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, there(path), "nobody lists it any more")
}

// The native client has a folder and a list of its own. A list that it cannot save is not
// changed, and the copy stays.
func TestForget_OfTheNativeClient(t *testing.T) {
	app, svc := startImports(t, config.LoadDetached)
	app.ImportInto("kubeconfigs-native")
	var saved []string
	var fails error
	app.KeepKubeconfigs(func(paths []string) error {
		if fails == nil {
			saved = slices.Clone(paths)
		}
		return fails
	})
	path := importProd(t, svc)
	testza.AssertEqual(t, "kubeconfigs-native", filepath.Base(filepath.Dir(path)))
	testza.AssertEqual(t, []string{path}, saved)

	fails = errors.New("the disk is full")
	_, err := svc.RemoveKubeconfigPath(path)
	testza.AssertEqual(t, fails, err)
	testza.AssertTrue(t, there(path))
	contextID(t, svc, "prod")

	fails = nil
	testza.AssertEqual(t, deletesCopy, svc.PreviewKubeconfigRemoval(path))
	_, err = svc.RemoveKubeconfigPath(path)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, there(path))
	testza.AssertLen(t, saved, 0)
}

// The user is told of a copy that cannot be deleted. The rest is done, and the copy is among
// those that are left, from where it can go later.
func TestForget_TellsOfACopyThatStays(t *testing.T) {
	_, svc := startImports(t, config.Load)
	path := importProd(t, svc)
	folder := filepath.Dir(path)
	testza.AssertNoError(t, os.Chmod(folder, 0o500))
	defer func() { _ = os.Chmod(folder, 0o700) }()
	contexts, err := svc.RemoveKubeconfigPath(path)
	_, kept := errors.AsType[*KeptCopyError](err)
	testza.AssertTrue(t, kept, err)
	testza.AssertContains(t, err.Error(), "The kubeconfig is forgotten, but klados' own copy of it, with its credentials, could not be deleted: remove "+path)
	testza.AssertLen(t, contexts, 1)
	testza.AssertLen(t, listedOnDisk(t), 0)

	testza.AssertEqual(t, []LeftCopy{{Path: path, Contexts: []string{"prod"}}}, svc.ListKubeconfigIssues().Left)
	testza.AssertNotNil(t, svc.DeleteKubeconfigCopy(path))
	testza.AssertNoError(t, os.Chmod(folder, 0o700))
	testza.AssertNoError(t, svc.DeleteKubeconfigCopy(path))
	testza.AssertFalse(t, there(path))
	testza.AssertLen(t, svc.ListKubeconfigIssues().Left, 0)
}

// What earlier versions left behind is told, and deleted when the user says so. Nothing else
// in the folder is, and nothing outside of it.
func TestLeftCopies(t *testing.T) {
	_, svc := startImports(t, config.Load)
	listed := importProd(t, svc)
	folder := filepath.Dir(listed)
	content := importableKubeconfig("old", "c", "https://old.invalid:6443")
	old := writeFile(t, folder, "0123abcd-2.yaml", content)
	broken := writeFile(t, folder, "ffffffff.yaml", "token: [")
	half := writeFile(t, folder, ".import-123", "token: x")
	other := writeFile(t, folder, "mine.yaml", content)
	outside := writeFile(t, t.TempDir(), "0123abcd.yaml", content)

	testza.AssertEqual(t, []LeftCopy{{Path: half}, {Path: old, Contexts: []string{"old"}}, {Path: broken}}, svc.ListKubeconfigIssues().Left)
	for _, path := range []string{listed, other, outside, filepath.Join(folder, "00000000.yaml")} {
		testza.AssertNotNil(t, svc.DeleteKubeconfigCopy(path), path)
	}
	for _, path := range []string{old, broken, half} {
		testza.AssertNoError(t, svc.DeleteKubeconfigCopy(path))
		testza.AssertFalse(t, there(path))
	}
	for _, path := range []string{listed, other, outside} {
		testza.AssertTrue(t, there(path), path)
	}
}
