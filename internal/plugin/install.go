package plugin

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CopyPluginDir copies a plugin directory into pluginsDir/<name> and returns the destination path.
func CopyPluginDir(srcDir, pluginsDir string) (string, error) {
	manifestData, err := os.ReadFile(filepath.Join(srcDir, "manifest.json"))
	if err != nil {
		return "", fmt.Errorf("reading manifest.json: %w", err)
	}
	var meta struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(manifestData, &meta); err != nil {
		return "", fmt.Errorf("parsing manifest.json: %w", err)
	}
	if !pluginNamePattern.MatchString(meta.Name) {
		return "", fmt.Errorf("invalid plugin name %q", meta.Name)
	}
	from, err := filepath.Abs(srcDir)
	if err != nil {
		return "", err
	}
	into, err := filepath.Abs(pluginsDir)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(from, into); err == nil && filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s is inside of the plugin's own folder, which would be copied into itself; have klados keep its state elsewhere", into)
	}
	destDir := filepath.Join(pluginsDir, meta.Name)
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return "", err
	}
	return destDir, copyDirContents(srcDir, destDir)
}

// Staged is a plugin that was fetched and is not installed.
type Staged struct {
	root string
	// Dir has its files.
	Dir string
}

const stagingPattern = ".install-*"

// Stage has fetch put a plugin into a folder beside the installed ones, where
// klados loads nothing from. The files that were looked at there are those that
// Install installs, whatever becomes of where they came from.
func Stage(pluginsDir string, fetch func(into string) error) (*Staged, error) {
	if err := os.MkdirAll(pluginsDir, 0o750); err != nil {
		return nil, fmt.Errorf("creating plugins dir: %w", err)
	}
	root, err := os.MkdirTemp(pluginsDir, stagingPattern)
	if err != nil {
		return nil, fmt.Errorf("creating staging dir: %w", err)
	}
	s := &Staged{root: root}
	if err := fetch(root); err != nil {
		s.Discard()
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		s.Discard()
		return nil, errors.Join(errors.New("no plugin was found in it"), err)
	}
	s.Dir = filepath.Join(root, entries[0].Name())
	return s, nil
}

// Install puts it in the place of dest, whose storage it takes over.
func (s *Staged) Install(dest string) error {
	err := activatePlugin(s.Dir, dest)
	// What was installed stays here when it could not be put back.
	if _, left := os.Lstat(s.Dir + previousSuffix); err == nil || errors.Is(left, fs.ErrNotExist) {
		s.Discard()
	}
	return err
}

// Discard throws it away.
func (s *Staged) Discard() { _ = os.RemoveAll(s.root) }

// abandonedAfter is when nobody waits for an answer about a staged plugin any
// more: klados ended before it came.
const abandonedAfter = 24 * time.Hour

// RemoveAbandoned removes what klados staged and never came to install.
func RemoveAbandoned(pluginsDir string) {
	left, _ := filepath.Glob(filepath.Join(pluginsDir, stagingPattern))
	for _, dir := range left {
		if fi, err := os.Lstat(dir); err == nil && fi.IsDir() && time.Since(fi.ModTime()) > abandonedAfter {
			_ = os.RemoveAll(dir)
		}
	}
}

// FetchLocal is the fetch of Stage for a folder or an archive on disk.
func FetchLocal(path string) (func(into string) error, error) {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, fmt.Errorf("accessing path: %w", err)
	case info.IsDir():
		return func(into string) error {
			if _, err := CopyPluginDir(path, into); err != nil {
				return fmt.Errorf("copying plugin dir: %w", err)
			}
			return nil
		}, nil
	case strings.HasSuffix(path, ".oci.tar.gz") || strings.HasSuffix(path, ".oci.tar"):
		return func(into string) error {
			if err := Unpack(path, into); err != nil {
				return fmt.Errorf("unpacking plugin: %w", err)
			}
			return nil
		}, nil
	}
	return nil, errors.New("unrecognised format: it must be an oci:// reference, a directory, or a .oci.tar or .oci.tar.gz file")
}

// Repository is the registry repository of an oci:// reference, without the tag
// or digest: where the versions of one plugin come from.
func Repository(ref string) string {
	ref = strings.TrimPrefix(ref, "oci://")
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndexByte(ref, ':'); i > strings.LastIndexByte(ref, '/') {
		ref = ref[:i]
	}
	return ref
}

func copyDirContents(src, dest string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == storageFile {
			return nil // klados' own
		}
		destPath := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(destPath, 0o750)
		}
		// As in an archive. A link leads to files of the user, a pipe never ends.
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", rel)
		}
		return copyFile(path, destPath)
	})
}

func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return cmp.Or(err, out.Close()) // a full disk may say so only then
}

// Remove deletes the folder of a plugin. It goes in one step first, so that
// another klados that is saving something of the plugin finds none.
func Remove(dir string) error {
	trash, err := os.MkdirTemp(filepath.Dir(dir), stagingPattern)
	if err != nil {
		return os.RemoveAll(dir)
	}
	defer os.RemoveAll(trash)
	if err := os.Rename(dir, filepath.Join(trash, "removed")); err != nil {
		return os.RemoveAll(dir)
	}
	return os.RemoveAll(trash)
}
