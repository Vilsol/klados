package cluster

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Vilsol/slox"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// Each kubeconfig file is resolved on its own: a context uses the cluster and
// user of the file that defines it. client-go's merged loading resolves names
// across files, first file wins, which wires a context to another file's
// server or credentials when two files reuse a cluster or user name
// ("default", "admin"). Only a name its own file does not define is looked up
// elsewhere, and only when exactly one other file defines it (split
// kubeconfigs: clusters, users and contexts in separate files).

// contextEntry is a context with the cluster and user it references.
type contextEntry struct {
	source    string
	isDefault bool
	// The files the cluster and user came from; equal to source unless
	// borrowed from another file.
	clusterSource string
	userSource    string
	// config holds this context, its cluster and its user. Never mutated
	// after load.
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

type loadedFile struct {
	kubeconfigSource
	cfg *clientcmdapi.Config
}

// definitionFor finds what a context in own references by name: own's
// definition if it has one, else the only other file's. Several other
// definitions, or none, is an error naming the candidates.
func definitionFor[T any](kind, name string, own loadedFile, files []loadedFile, defs func(*clientcmdapi.Config) map[string]T) (T, string, string) {
	var zero T
	if def, ok := defs(own.cfg)[name]; ok {
		return def, own.path, ""
	}
	var found []string
	var def T
	for _, f := range files {
		if f.path == own.path {
			continue
		}
		if d, ok := defs(f.cfg)[name]; ok {
			def = d
			found = append(found, f.path)
		}
	}
	switch len(found) {
	case 1:
		return def, found[0], ""
	case 0:
		return zero, "", fmt.Sprintf("%s %q is not defined in any loaded kubeconfig", kind, name)
	default:
		return zero, "", fmt.Sprintf("%s %q is not defined in this file and is defined in several others: %s", kind, name, strings.Join(found, ", "))
	}
}

func newContextEntry(name string, own loadedFile, files []loadedFile) *contextEntry {
	kctx := own.cfg.Contexts[name]
	cfg := clientcmdapi.NewConfig()
	cfg.CurrentContext = name
	cfg.Contexts[name] = kctx
	e := &contextEntry{source: own.path, isDefault: own.isDefault, config: cfg}
	c, src, problem := definitionFor("cluster", kctx.Cluster, own, files, func(c *clientcmdapi.Config) map[string]*clientcmdapi.Cluster { return c.Clusters })
	if problem != "" {
		e.invalid = problem
	} else {
		cfg.Clusters[kctx.Cluster] = c
		e.clusterSource = src
	}
	if kctx.AuthInfo == "" {
		return e
	}
	u, src, problem := definitionFor("user", kctx.AuthInfo, own, files, func(c *clientcmdapi.Config) map[string]*clientcmdapi.AuthInfo { return c.AuthInfos })
	if problem != "" {
		if e.invalid == "" {
			e.invalid = problem
		}
	} else {
		cfg.AuthInfos[kctx.AuthInfo] = u
		e.userSource = src
	}
	return e
}

// restConfig builds the client configuration from the entry alone. Refreshed
// auth-provider tokens are written back to the file that defines the user.
func (e *contextEntry) restConfig(name string) (*rest.Config, error) {
	if e.invalid != "" {
		return nil, e.unusable(name)
	}
	return e.clientConfig(name, &clientcmd.ConfigOverrides{}).ClientConfig()
}

func (e *contextEntry) clientConfig(name string, overrides *clientcmd.ConfigOverrides) clientcmd.ClientConfig {
	access := &clientcmd.ClientConfigLoadingRules{ExplicitPath: e.userSource}
	if e.userSource == "" {
		access.ExplicitPath = e.source
	}
	return clientcmd.NewNonInteractiveClientConfig(*e.config, name, overrides, access)
}

// UnusableContextError is a context whose cluster or user cannot be resolved.
type UnusableContextError struct {
	Context string
	Path    string
	Reason  string
}

func (e *UnusableContextError) Error() string {
	return fmt.Sprintf("context %q in %s: %s", e.Context, e.Path, e.Reason)
}

func (e *contextEntry) unusable(name string) error {
	return &UnusableContextError{Context: name, Path: e.source, Reason: e.invalid}
}

func (e *contextEntry) server() string {
	kctx := e.config.Contexts[e.config.CurrentContext]
	if c, ok := e.config.Clusters[kctx.Cluster]; ok {
		return c.Server
	}
	return ""
}

// sameFiles reports whether the context and its cluster and user still come
// from the files they came from in prev.
func (e *contextEntry) sameFiles(prev *contextEntry) bool {
	return e.source == prev.source && e.clusterSource == prev.clusterSource && e.userSource == prev.userSource
}

// hash covers everything that decides how the context connects: the context
// entry, its cluster (server, CA) and its user (certificates, tokens, exec
// config). A change means live connections hold stale credentials.
func (e *contextEntry) hash() string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(e.invalid)
	_ = enc.Encode(e.config)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// loadContextEntries reads every source. A file that cannot be read is an
// error entry and the others still load; a context name defined again by a
// later file stays with the earlier one and the later one is shadowed.
func loadContextEntries(ctx context.Context, extraPaths []string) (map[string]*contextEntry, KubeconfigIssues) {
	issues := KubeconfigIssues{Errors: []SourceError{}, Shadowed: []ShadowedContext{}}
	var files []loadedFile
	for _, src := range kubeconfigSources(extraPaths) {
		cfg, err := ReadKubeconfigFile(src.path)
		if err != nil {
			// Missing default files are normal (no ~/.kube/config yet).
			if src.isDefault && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			issues.Errors = append(issues.Errors, SourceError{Path: src.path, Error: err.Error()})
			continue
		}
		files = append(files, loadedFile{kubeconfigSource: src, cfg: cfg})
	}

	entries := map[string]*contextEntry{}
	for _, f := range files {
		names := make([]string, 0, len(f.cfg.Contexts))
		for name := range f.cfg.Contexts {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if prev, ok := entries[name]; ok {
				issues.Shadowed = append(issues.Shadowed, ShadowedContext{Name: name, SourcePath: f.path, HiddenBy: prev.source})
				continue
			}
			e := newContextEntry(name, f, files)
			if e.invalid != "" {
				issues.Errors = append(issues.Errors, SourceError{Path: f.path, Context: name, Error: e.invalid})
			}
			kctx := e.config.Contexts[name]
			if e.clusterSource != "" && e.clusterSource != f.path {
				slox.Info(ctx, "kubeconfig context uses a cluster from another file", "context", name, "path", f.path, "cluster", kctx.Cluster, "from", e.clusterSource)
			}
			if e.userSource != "" && e.userSource != f.path {
				slox.Info(ctx, "kubeconfig context uses a user from another file", "context", name, "path", f.path, "user", kctx.AuthInfo, "from", e.userSource)
			}
			entries[name] = e
		}
	}
	return entries, issues
}
