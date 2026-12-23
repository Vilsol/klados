package author

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/schema"
)

//go:embed all:scaffold
var scaffold embed.FS

// NewPlugin is what `klados plugin init` writes.
type NewPlugin struct {
	Name, DisplayName string
	// SDK is the folder of the Go SDK, for a plugin with a Wasm module. The SDK is
	// not published yet.
	SDK string
}

var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)

// Write makes the plugin in dir, which must be new or empty, and lists its files.
func (n NewPlugin) Write(dir string) (files []string, err error) {
	if n.Name == "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		n.Name = filepath.Base(abs)
	}
	if !pluginName.MatchString(n.Name) {
		return nil, fmt.Errorf("%q is no name for a plugin: use lowercase letters, digits and hyphens", n.Name)
	}
	if n.DisplayName == "" {
		n.DisplayName = strings.ReplaceAll(n.Name, "-", " ")
		n.DisplayName = strings.ToUpper(n.DisplayName[:1]) + n.DisplayName[1:]
	}
	if there, err := os.ReadDir(dir); err == nil && len(there) > 0 {
		return nil, fmt.Errorf("%s is not empty", dir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	parts, host := []string{"plain"}, "2.0.0"
	if n.SDK != "" {
		// Data functions came with 2.1.0.
		parts, host = append(parts, "wasm"), "2.1.0"
		if n.SDK, err = sdkFrom(dir, n.SDK); err != nil {
			return nil, err
		}
	}
	fill := strings.NewReplacer("__NAME__", n.Name, "__DISPLAY__", n.DisplayName, "__HOST__", host, "__SDK__", n.SDK)
	out := map[string]string{".schemas/ui.v1.json": string(schema.UI), ".schemas/manifest.v1.json": string(schema.Manifest)}
	for _, part := range parts {
		from, err := fs.Sub(scaffold, "scaffold/"+part)
		if err != nil {
			return nil, err
		}
		err = fs.WalkDir(from, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			src, err := fs.ReadFile(from, name)
			// Go would take these for files of klados.
			name = strings.TrimSuffix(name, ".tmpl")
			if name == "gitignore" {
				name = ".gitignore"
			}
			out[name] = fill.Replace(string(src))
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	for name, src := range out {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			return nil, err
		}
		files = append(files, name)
	}
	return files, nil
}

// sdkFrom is the SDK's folder as the go.mod in dir names it.
func sdkFrom(dir, sdk string) (string, error) {
	if _, err := os.Stat(filepath.Join(sdk, "go.mod")); err != nil {
		return "", fmt.Errorf("%s is not the Go SDK: %w", sdk, err)
	}
	if filepath.IsAbs(sdk) {
		return sdk, nil
	}
	from, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if sdk, err = filepath.Abs(sdk); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(from, sdk)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(rel, "..") {
		rel = "./" + rel
	}
	return filepath.ToSlash(rel), nil
}
