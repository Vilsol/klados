package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/statefile"
)

// Consent is what the user agreed to for a plugin. It is of klados' own, beside
// config.json: nothing that a plugin can reach writes it.
type Consent struct {
	// Dir is the folder in the plugins folder that it is for: another one that
	// calls itself the same is another plugin.
	Dir         string `json:"dir"`
	DisplayName string `json:"displayName"`
	Version     string `json:"version"`
	// Source is the registry repository it came from, "" for a file or a folder.
	Source string `json:"source,omitempty"`
	// Permissions are those of PermissionKeys.
	Permissions []string `json:"permissions"`
	// Manifest is the digest of the manifest that was agreed to.
	Manifest string `json:"manifest"`
	// Confirmed is false for a plugin that was there before klados asked.
	Confirmed bool `json:"confirmed"`
	// Components is the digest of the JavaScript that the user trusts with the
	// whole of klados, "" for none.
	Components string `json:"components,omitempty"`
	// Development: klados asks nothing when the plugin's files change on disk.
	Development bool      `json:"development,omitempty"`
	At          time.Time `json:"at"`
}

// The permissions that are not verbs on a kind, as Consent and the command line
// name them.
const (
	KeyLogs             = "logs"
	KeyExec             = "exec"
	KeyStorage          = "storage"
	KeyEvents           = "events"
	KeyMetrics          = "metrics"
	KeyBackgroundWrites = "backgroundWrites"
	// KeyJavaScript is no permission of the manifest: --allow names the trust in
	// the plugin's components with it.
	KeyJavaScript = "javascript"
	wasiPrefix    = "wasi."
)

// PermissionKeys names all that a manifest asks for, sorted: "logs", or
// "core.v1.pods:get" for a verb on a kind.
func PermissionKeys(p *types.Permissions) []string {
	if p == nil {
		return []string{}
	}
	keys := map[string]bool{}
	for key, asked := range map[string]*bool{
		KeyLogs: p.Logs, KeyExec: p.Exec, KeyStorage: p.Storage, KeyEvents: p.Events, KeyMetrics: p.Metrics, KeyBackgroundWrites: p.BackgroundWrites,
	} {
		keys[key] = asked != nil && *asked
	}
	if w := p.Wasi; w != nil {
		for key, asked := range map[string]*bool{"clock": w.Clock, "env": w.Env, "filesystem": w.Filesystem, "network": w.Network} {
			keys[wasiPrefix+key] = asked != nil && *asked
		}
	}
	for _, r := range p.Resources {
		for _, v := range r.Verbs {
			keys[gvrKey(r)+":"+string(v)] = true
		}
	}
	maps.DeleteFunc(keys, func(_ string, asked bool) bool { return !asked })
	return append([]string{}, slices.Sorted(maps.Keys(keys))...)
}

func gvrKey(r types.ResourcePermission) string {
	group := r.Group
	if group == "" {
		group = "core"
	}
	return group + "." + r.Version + "." + r.Resource
}

// Asks lists what m asks for that c does not cover.
func (c Consent) Asks(m *types.ManifestV1Json) []string {
	return slices.DeleteFunc(PermissionKeys(m.Permissions), func(key string) bool { return slices.Contains(c.Permissions, key) })
}

// Covers tells whether the plugin in dir may run as its manifest is.
func (c Consent) Covers(dir string, m *types.ManifestV1Json) bool {
	return c.Dir == filepath.Base(dir) && (c.Development || len(c.Asks(m)) == 0)
}

// Digest names some content.
func Digest(data []byte) string {
	h := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(h[:])
}

// ManifestDigest is the digest of the manifest in dir.
func ManifestDigest(dir string) (string, error) {
	data, err := ReadFile(filepath.Join(dir, "manifest.json"), maxManifest)
	if err != nil {
		return "", err
	}
	return Digest(data), nil
}

// IsScript tells whether a browser would run the file as a module.
func IsScript(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".js" || ext == ".mjs"
}

// ComponentsDigest is the digest of the JavaScript in dir.
func ComponentsDigest(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == "node_modules":
			return filepath.SkipDir // not served
		case d.IsDir() || !IsScript(path):
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file", d.Name())
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %x\n", filepath.ToSlash(rel), sum.Sum(nil))
		return nil
	})
	if err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// Consents is the file with what the user said of each plugin, by name: the
// consent, and whether it is disabled. Every klados on the computer shares it, so
// it is read each time, and changed under a lock.
type Consents struct {
	path string
	mu   sync.Mutex
	// unsaved is what could not be written, for as long as klados runs.
	unsaved *consentFile
}

type consentFile struct {
	SchemaVersion int                `json:"schemaVersion"`
	Plugins       map[string]Consent `json:"plugins"`
	// Disabled is nil until AdoptDisabled.
	Disabled []string `json:"disabled"`
}

func (f consentFile) clone() consentFile {
	f.Plugins, f.Disabled = maps.Clone(f.Plugins), slices.Clone(f.Disabled)
	return f
}

// NewConsents has the consents in configDir, klados' folder of settings.
func NewConsents(configDir string) *Consents {
	return &Consents{path: filepath.Join(configDir, "plugins.json")}
}

// Get returns the consent to the plugin name. A file that cannot be read has
// none.
func (c *Consents) Get(name string) (Consent, bool) {
	consent, ok := c.All()[name]
	return consent, ok
}

// All returns every consent, by the name of the plugin.
func (c *Consents) All() map[string]Consent {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, _ := c.read()
	return f.Plugins
}

// Disabled names the plugins that the user turned off.
func (c *Consents) Disabled() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, _ := c.read()
	return f.Disabled
}

// SetDisabled turns a plugin off, or on again. The error is that of Update.
func (c *Consents) SetDisabled(name string, off bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.update(func(f *consentFile, _ error) {
		f.Disabled = append([]string{}, slices.DeleteFunc(f.Disabled, func(n string) bool { return n == name })...)
		if off {
			f.Disabled = append(f.Disabled, name)
		}
	})
}

// AdoptDisabled takes over the plugins that config.json had as disabled, when
// this file never had any.
func (c *Consents) AdoptDisabled(names []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f, _ := c.read(); f.Disabled != nil {
		return nil
	}
	return c.update(func(f *consentFile, _ error) {
		if f.Disabled == nil {
			f.Disabled = append([]string{}, names...)
		}
	})
}

// Path is the file.
func (c *Consents) Path() string { return c.path }

func (c *Consents) read() (consentFile, error) {
	if c.unsaved != nil {
		return c.unsaved.clone(), nil
	}
	f := consentFile{Plugins: map[string]Consent{}}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return consentFile{Plugins: map[string]Consent{}}, fmt.Errorf("%s is corrupt: %w", c.path, err)
	}
	if f.Plugins == nil {
		f.Plugins = map[string]Consent{}
	}
	return f, nil
}

// Update changes the consents. An error says that they could not be written:
// they apply until klados ends.
func (c *Consents) Update(fn func(map[string]Consent)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.update(func(f *consentFile, _ error) { fn(f.Plugins) })
}

// lockWait is how long a change waits for one of another klados, which takes
// milliseconds.
const lockWait = 2 * time.Second

func (c *Consents) update(fn func(f *consentFile, readErr error)) error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o750); err != nil {
		return c.keep(fn, err)
	}
	lock := flock.New(c.path+".lock", flock.SetPermissions(0o600))
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	// Without it a change that another klados makes just now can be lost, which
	// is better than losing this one for certain.
	_, _ = lock.TryLockContext(ctx, 10*time.Millisecond)
	defer func() { _ = lock.Close() }()
	f, err := c.read()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		if _, aside := statefile.SetAside(c.path); aside != nil {
			return c.keep(fn, errors.Join(err, aside))
		}
	}
	fn(&f, err)
	f.SchemaVersion = 1
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := statefile.Write(c.path, data, 0o600); err != nil {
		c.unsaved = &f
		return err
	}
	c.unsaved = nil
	return nil
}

func (c *Consents) keep(fn func(*consentFile, error), cause error) error {
	f, err := c.read()
	fn(&f, err)
	c.unsaved = &f
	return cause
}

// Adopt counts the plugins in dirs as agreed to as they are now, though not
// confirmed, when klados never kept a consent before.
func (c *Consents) Adopt(l *Loader, dirs []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.read(); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return c.update(func(f *consentFile, readErr error) {
		all := f.Plugins
		if !errors.Is(readErr, fs.ErrNotExist) {
			return // another klados was faster
		}
		for _, dir := range dirs {
			m, err := l.Manifest(dir)
			if err != nil {
				continue // it does not run today either
			}
			if _, taken := all[m.Name]; taken {
				continue
			}
			consent, err := NewConsent(dir, m)
			if err != nil {
				continue
			}
			if writesByItself(m) && !slices.Contains(consent.Permissions, KeyBackgroundWrites) {
				consent.Permissions = append(consent.Permissions, KeyBackgroundWrites)
			}
			if HasComponents(m) {
				consent.Components, _ = ComponentsDigest(dir)
			}
			all[m.Name] = consent
		}
	})
}

// NewConsent is the consent to all that the plugin in dir asks for, and not to
// its JavaScript. Nobody confirmed it yet.
func NewConsent(dir string, m *types.ManifestV1Json) (Consent, error) {
	digest, err := ManifestDigest(dir)
	if err != nil {
		return Consent{}, err
	}
	return Consent{Dir: filepath.Base(dir), DisplayName: m.DisplayName, Version: m.Version, Permissions: PermissionKeys(m.Permissions), Manifest: digest, At: time.Now().UTC().Truncate(time.Second)}, nil
}

// writesByItself tells whether a plugin from before backgroundWrites could
// change a cluster with nobody asking.
func writesByItself(m *types.ManifestV1Json) bool {
	return hasWasm(m) && slices.ContainsFunc(PermissionKeys(m.Permissions), func(key string) bool {
		_, verb, _ := strings.Cut(key, ":")
		return key == KeyExec || writeVerbs[verb]
	})
}

var writeVerbs = map[string]bool{"create": true, "update": true, "patch": true, "delete": true}

func hasWasm(m *types.ManifestV1Json) bool {
	return m.Extensions != nil && m.Extensions.Enrichers != nil
}
