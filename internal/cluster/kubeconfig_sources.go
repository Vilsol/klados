package cluster

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// Each kubeconfig file is resolved on its own: a context only ever sees the
// cluster and user of the file that defines it. client-go's merged loading
// resolves names across files, first file wins, which wires a context to
// another file's server or credentials when two files reuse a cluster or
// user name ("default", "admin").

// contextEntry is a context as its own file defines it.
type contextEntry struct {
	source    string
	isDefault bool
	// config holds this context, and the cluster and user it names, all from
	// source. Never mutated after load.
	config *clientcmdapi.Config
	// invalid says why the context cannot connect; empty when it can.
	invalid string
}

// ShadowedContext is a context hidden because an earlier file defines a
// context of the same name.
type ShadowedContext struct {
	Name       string `json:"name"`
	SourcePath string `json:"sourcePath"`
	HiddenBy   string `json:"hiddenBy"`
}

// SourceError is a kubeconfig file, or one context in it (Context set), that
// cannot be used.
type SourceError struct {
	Path    string `json:"path"`
	Context string `json:"context,omitempty"`
	Error   string `json:"error"`
}

type KubeconfigIssues struct {
	Errors   []SourceError     `json:"errors"`
	Shadowed []ShadowedContext `json:"shadowed"`
}

type kubeconfigSource struct {
	path      string
	isDefault bool
}

// kubeconfigSources lists the files to load in precedence order: the default
// paths ($KUBECONFIG's list, else ~/.kube/config), then extraPaths. A file
// listed twice loads once, at its first position.
func kubeconfigSources(extraPaths []string) []kubeconfigSource {
	seen := map[string]bool{}
	var out []kubeconfigSource
	add := func(p string, isDefault bool) {
		key := filepath.Clean(p)
		if p == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, kubeconfigSource{path: p, isDefault: isDefault})
	}
	for _, p := range clientcmd.NewDefaultClientConfigLoadingRules().Precedence {
		add(p, true)
	}
	for _, p := range extraPaths {
		add(p, false)
	}
	return out
}

var yamlLine = regexp.MustCompile(`line \d+`)

// ReadKubeconfigFile loads one kubeconfig file and resolves relative paths in
// it (certificates, token files, exec commands) against its directory, as
// kubectl does. A parse error never carries file content, only the line.
func ReadKubeconfigFile(path string) (*clientcmdapi.Config, error) {
	cfg, err := clientcmd.LoadFromFile(path)
	if err != nil {
		if _, ok := errors.AsType[*fs.PathError](err); ok {
			return nil, err
		}
		if line := yamlLine.FindString(err.Error()); line != "" {
			return nil, fmt.Errorf("%s: not a valid kubeconfig (%s)", path, line)
		}
		return nil, fmt.Errorf("%s: not a valid kubeconfig", path)
	}
	if err := clientcmd.ResolveLocalPaths(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func newContextEntry(name string, file *clientcmdapi.Config, src kubeconfigSource) *contextEntry {
	kctx := file.Contexts[name]
	cfg := clientcmdapi.NewConfig()
	cfg.CurrentContext = name
	cfg.Contexts[name] = kctx
	e := &contextEntry{source: src.path, isDefault: src.isDefault, config: cfg}
	if c, ok := file.Clusters[kctx.Cluster]; ok {
		cfg.Clusters[kctx.Cluster] = c
	} else {
		e.invalid = fmt.Sprintf("cluster %q is not defined in this file", kctx.Cluster)
	}
	if kctx.AuthInfo != "" {
		if u, ok := file.AuthInfos[kctx.AuthInfo]; ok {
			cfg.AuthInfos[kctx.AuthInfo] = u
		} else if e.invalid == "" {
			e.invalid = fmt.Sprintf("user %q is not defined in this file", kctx.AuthInfo)
		}
	}
	return e
}

// restConfig builds the client configuration from the entry alone. Refreshed
// auth-provider tokens are written back to the entry's own file.
func (e *contextEntry) restConfig(name string) (*rest.Config, error) {
	if e.invalid != "" {
		return nil, fmt.Errorf("context %q in %s: %s", name, e.source, e.invalid)
	}
	access := &clientcmd.ClientConfigLoadingRules{ExplicitPath: e.source}
	return clientcmd.NewNonInteractiveClientConfig(*e.config, name, &clientcmd.ConfigOverrides{}, access).ClientConfig()
}

func (e *contextEntry) server() string {
	kctx := e.config.Contexts[e.config.CurrentContext]
	if c, ok := e.config.Clusters[kctx.Cluster]; ok {
		return c.Server
	}
	return ""
}

// hash covers everything that decides how the context connects: its file,
// the context entry, its cluster (server, CA) and its user (certificates,
// tokens, exec config). A change means live connections hold stale
// credentials, or another file's.
func (e *contextEntry) hash() string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(e.source)
	_ = enc.Encode(e.config)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// loadContextEntries reads every source. A file that cannot be read is an
// error entry and the others still load; a context name defined again by a
// later file stays with the earlier one and the later one is shadowed.
func loadContextEntries(extraPaths []string) (map[string]*contextEntry, KubeconfigIssues) {
	entries := map[string]*contextEntry{}
	issues := KubeconfigIssues{Errors: []SourceError{}, Shadowed: []ShadowedContext{}}
	for _, src := range kubeconfigSources(extraPaths) {
		file, err := ReadKubeconfigFile(src.path)
		if err != nil {
			// Missing default files are normal (no ~/.kube/config yet).
			if src.isDefault && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			issues.Errors = append(issues.Errors, SourceError{Path: src.path, Error: err.Error()})
			continue
		}
		names := make([]string, 0, len(file.Contexts))
		for name := range file.Contexts {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if prev, ok := entries[name]; ok {
				issues.Shadowed = append(issues.Shadowed, ShadowedContext{Name: name, SourcePath: src.path, HiddenBy: prev.source})
				continue
			}
			e := newContextEntry(name, file, src)
			if e.invalid != "" {
				issues.Errors = append(issues.Errors, SourceError{Path: src.path, Context: name, Error: e.invalid})
			}
			entries[name] = e
		}
	}
	return entries, issues
}
