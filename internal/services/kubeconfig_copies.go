package services

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/visible"
)

// An imported kubeconfig is a copy, which has the credentials. The desktop app and
// `klados serve` list theirs in config.json, the native client in session-native.json.
// A copy goes once no list has it.

// copyName is what klados calls a copy (newImportPath), and what one is called while it
// is written (writeFileAtomic).
var copyName = regexp.MustCompile(`^([0-9a-f]{8}(-[0-9]+)?\.yaml|\.import-[0-9]+)$`)

// isCopy says whether the file at path is a copy that klados made, and not one, or a
// link, that somebody put into its folder.
func (a *AppService) isCopy(path string) bool {
	if filepath.Dir(path) != a.importsDir() || !copyName.MatchString(filepath.Base(path)) {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// listedByOthers says whether a list that this klados does not save has the file at
// path, or cannot be read.
func (a *AppService) listedByOthers(path string) bool {
	var lists []string
	if a.config.Detached() || a.Second() {
		lists = append(lists, filepath.Join(xdg.ConfigHome, "klados", "config.json"))
	}
	if a.keepKubeconfigs == nil {
		lists = append(lists, filepath.Join(xdg.StateHome, "klados", "session-native.json"))
	}
	return slices.ContainsFunc(lists, func(file string) bool {
		data, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			return false
		}
		var list struct {
			KubeconfigPaths []string `json:"kubeconfigPaths"`
		}
		return err != nil || json.Unmarshal(data, &list) != nil || cluster.KubeconfigListed(path, list.KubeconfigPaths)
	})
}

// deleteCopy deletes the file at path, which this klados has no longer in its saved
// list, if it is a copy that no other list has.
func (a *AppService) deleteCopy(path string) error {
	if !a.isCopy(path) || a.listedByOthers(path) {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// KeptCopyError says that a kubeconfig was removed, but not klados' copy of it. Err has
// its path.
type KeptCopyError struct{ Err error }

func (e *KeptCopyError) Error() string {
	return "The kubeconfig is forgotten, but klados' own copy of it, with its credentials, could not be deleted: " + e.Err.Error()
}
func (e *KeptCopyError) Unwrap() error { return e.Err }

// LeftCopy is a copy that no list has. Before klados deleted them they stayed when the
// user removed the kubeconfig.
type LeftCopy struct {
	Path string `json:"path"`
	// Contexts are the names in it, as far as it can be read.
	Contexts []string `json:"contexts,omitempty"`
}

func (a *AppService) leftCopies() (out []LeftCopy) {
	entries, _ := os.ReadDir(a.importsDir())
	var listed []string
	a.config.Read(func(c *config.Config) { listed = slices.Clone(c.KubeconfigPaths) })
	for _, e := range entries {
		path := filepath.Join(a.importsDir(), e.Name())
		if !a.isCopy(path) || cluster.KubeconfigListed(path, listed) || a.listedByOthers(path) {
			continue
		}
		left := LeftCopy{Path: path}
		if parsed, err := cluster.ReadKubeconfigFile(path); err == nil {
			for _, name := range slices.Sorted(maps.Keys(parsed.Contexts)) {
				left.Contexts = append(left.Contexts, visible.Name(name))
			}
		}
		out = append(out, left)
	}
	return out
}

// DeleteKubeconfigCopy deletes one of KubeconfigIssues.Left.
func (c *ClusterService) DeleteKubeconfigCopy(path string) error {
	if !slices.ContainsFunc(c.appService.leftCopies(), func(l LeftCopy) bool { return l.Path == path }) {
		return errors.New("this copy is gone already, or klados uses it again")
	}
	return os.Remove(path)
}

// PreviewKubeconfigRemoval says what RemoveKubeconfigPath would do, for the question
// before it.
func (c *ClusterService) PreviewKubeconfigRemoval(path string) string {
	var paths []string
	c.appService.Config().Read(func(cfg *config.Config) { paths = slices.Clone(cfg.KubeconfigPaths) })
	if cluster.KubeconfigListed(path, slices.DeleteFunc(paths, func(p string) bool { return p == path })) {
		return "Klados also reads this kubeconfig by another path, so its clusters stay in the list. The file is kept: " + path
	}
	var names []string
	for _, id := range c.manager().SourceContexts(path) {
		names = append(names, c.manager().DisplayName(string(id)))
	}
	says := "Klados stops reading this kubeconfig. "
	switch len(names) {
	case 0:
	case 1:
		says = "Klados forgets " + names[0] + ", with its settings and saved port-forwards. "
	default:
		says = "Klados forgets " + some(names) + ", with their settings and saved port-forwards. "
	}
	switch {
	case !c.appService.isCopy(path):
		return says + "The file is kept: " + path
	case c.appService.listedByOthers(path):
		return says + "Klados' own copy of the file is kept, as another klados uses it: " + path
	}
	return says + "Klados' own copy of the file, with its credentials, is deleted. The file that you imported it from is not touched."
}
