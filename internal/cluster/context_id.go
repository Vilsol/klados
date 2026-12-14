package cluster

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// ContextID identifies a loaded kubeconfig context: "k" and 10 hex digits of
// sha256(canonical source path, NUL, context name). It contains no ":" and
// is safe in URLs and event topics. The context name is for display only;
// see docs/KUBECONFIG_IDENTITY.md, "Contract as built".
type ContextID string

// idHexLen is the length of an id's hash part; a derived id that is already
// taken grows by idHexStep digits until it is free.
const (
	idHexLen  = 10
	idHexStep = 6
)

func deriveContextID(source, name string, hexLen int) ContextID {
	sum := sha256.Sum256([]byte(source + "\x00" + name))
	return ContextID("k" + hex.EncodeToString(sum[:])[:min(hexLen, 2*sha256.Size)])
}

// canonicalSource is the path a context id is derived from: the kubeconfig
// path made absolute against the working directory, cleaned, with symlinks
// resolved. For a file that does not exist, the symlinks of its directory are
// resolved. "~" is not expanded: the path is opened as written, as kubectl
// does.
func canonicalSource(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(dir, filepath.Base(abs))
	}
	return abs
}

// KnownContext is what the Manager remembers of a context it has loaded, so
// that its id survives a moved file (re-homing) and restarts. Server is the
// API server URL the context resolved to, User the name of its user entry
// (not its credentials).
type KnownContext struct {
	ID     ContextID `json:"id"`
	Source string    `json:"source"`
	Name   string    `json:"name"`
	Server string    `json:"server,omitempty"`
	User   string    `json:"user,omitempty"`
}

// ContextMemory persists KnownContexts between runs.
type ContextMemory interface {
	LoadKnownContexts() []KnownContext
	SaveKnownContexts([]KnownContext) error
}

// NameMatch says how a context name resolved.
type NameMatch int

const (
	NameUnknown NameMatch = iota
	NameUnique
	// NameAmbiguous: several loaded contexts have the name; the id returned
	// is the first in load order, the one the name meant before ids.
	NameAmbiguous
)

type idInput struct {
	source       string
	name         string
	server, user string
}

type sourceName struct{ source, name string }

// assignContextIDs gives each input its id. A remembered (source, name) keeps
// its id. A new one takes over the id of a remembered context whose source is
// gone (neither loaded nor broken) when they match one to one on name, server
// and user; otherwise it gets its derived id, lengthened while that is taken
// or reserved. loaded holds the sources that were read, broken those listed
// and present but unreadable: what is remembered of a broken source is kept
// untouched. It returns the ids, what to remember next, and the re-homed
// inputs with the source each id came from.
func assignContextIDs(in []idInput, loaded, broken map[string]bool, known []KnownContext, derive func(source, name string, hexLen int) ContextID) ([]ContextID, []KnownContext, map[int]string) {
	remembered := make(map[sourceName]ContextID, len(known))
	for _, k := range known {
		remembered[sourceName{k.Source, k.Name}] = k.ID
	}
	ids := make([]ContextID, len(in))
	taken := map[ContextID]bool{}
	for i, c := range in {
		if id, ok := remembered[sourceName{c.source, c.name}]; ok && !taken[id] {
			ids[i] = id
			taken[id] = true
		}
	}

	var orphans, kept []KnownContext
	for _, k := range known {
		switch {
		case broken[k.Source]:
			kept = append(kept, k)
			taken[k.ID] = true
		case !loaded[k.Source] && !taken[k.ID]:
			orphans = append(orphans, k)
		}
	}

	candidates := make([][]int, len(orphans))
	matchedBy := map[int]int{}
	for o, k := range orphans {
		if k.Server == "" {
			continue
		}
		for i, c := range in {
			if ids[i] == "" && c.name == k.Name && c.server == k.Server && c.user == k.User {
				candidates[o] = append(candidates[o], i)
				matchedBy[i]++
			}
		}
	}
	rehomed := map[int]string{}
	var unclaimed []KnownContext
	for o, k := range orphans {
		if len(candidates[o]) == 1 && matchedBy[candidates[o][0]] == 1 {
			i := candidates[o][0]
			ids[i] = k.ID
			taken[k.ID] = true
			rehomed[i] = k.Source
			continue
		}
		unclaimed = append(unclaimed, k)
		taken[k.ID] = true
	}

	for i, c := range in {
		if ids[i] != "" {
			continue
		}
		id := derive(c.source, c.name, idHexLen)
		for n := idHexLen + idHexStep; taken[id] && n < 2*sha256.Size+idHexStep; n += idHexStep {
			id = derive(c.source, c.name, n)
		}
		ids[i] = id
		taken[id] = true
	}

	next := make([]KnownContext, 0, len(in)+len(kept)+len(unclaimed))
	for i, c := range in {
		next = append(next, KnownContext{ID: ids[i], Source: c.source, Name: c.name, Server: c.server, User: c.user})
	}
	next = append(next, kept...)
	next = append(next, unclaimed...)
	return ids, next, rehomed
}

// sourceLabels gives each path the shortest trailing run of its path
// elements that no other path in paths ends with ("work.yaml", "x/config").
func sourceLabels(paths []string) []string {
	split := make([][]string, len(paths))
	for i, p := range paths {
		split[i] = strings.Split(filepath.ToSlash(filepath.Clean(p)), "/")
	}
	labels := make([]string, len(paths))
	for i, parts := range split {
		for n := 1; n <= len(parts); n++ {
			label := strings.Join(parts[len(parts)-n:], "/")
			unique := true
			for j, other := range split {
				if j != i && strings.HasSuffix("/"+strings.Join(other, "/"), "/"+label) {
					unique = false
					break
				}
			}
			labels[i] = label
			if unique {
				break
			}
		}
	}
	return labels
}
