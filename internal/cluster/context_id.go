package cluster

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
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

// LooksLikeID reports whether s has the form of a derived context id: "k"
// and 10, 16, ... or 64 lowercase hex digits. Stored state under such a key
// is an id's, never a context name's, even when no context has the id now.
func LooksLikeID(s string) bool {
	n := len(s) - 1
	if n < 10 || n > 2*sha256.Size || (n-10)%6 != 0 || s[0] != 'k' {
		return false
	}
	for _, c := range s[1:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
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
// (not its credentials). Retired marks a context removed from a file that
// still loads, or from a path the user removed: never re-homed, remembered
// only to keep its id reserved while state is stored under it. Emptied marks
// a context kept while its file loads without any of its remembered
// contexts: if the file then goes away, the context was deleted, not moved,
// and is retired.
type KnownContext struct {
	ID      ContextID `json:"id"`
	Source  string    `json:"source"`
	Name    string    `json:"name"`
	Server  string    `json:"server,omitempty"`
	User    string    `json:"user,omitempty"`
	Retired bool      `json:"retired,omitempty"`
	Emptied bool      `json:"emptied,omitempty"`
}

// ContextMemory persists KnownContexts between runs. StoredIDs lists the ids
// that settings or session state is stored under.
type ContextMemory interface {
	LoadKnownContexts() []KnownContext
	SaveKnownContexts([]KnownContext) error
	StoredIDs() map[ContextID]bool
}

// sameKnown reports whether a and b remember the same, in any order: a load
// that only reorders the files saves nothing.
func sameKnown(a, b []KnownContext) bool {
	if len(a) != len(b) {
		return false
	}
	count := map[KnownContext]int{}
	for _, k := range a {
		count[k]++
	}
	for _, k := range b {
		if count[k]--; count[k] < 0 {
			return false
		}
	}
	return true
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
// its id; of entries that share an id (a hand-edited or merged memory) only
// one is kept. A new one takes over the id of a remembered context whose source is
// gone (neither loaded nor broken) when they match one to one on name, server
// and user; otherwise it gets its derived id, lengthened while that is taken
// or reserved. loaded holds the sources that were read, broken those listed
// and present but unreadable. What is remembered of a broken source is kept
// untouched, and so is what is remembered of a loaded source none of whose
// remembered contexts loaded (read empty or half written in a rewrite). A
// context removed from a file that loads is retired: kept, never re-homed,
// while hasState says something is stored under its id. An orphan nobody
// claims is kept, unless nothing is stored under its id and the id is the one
// its source derives (forgetting it loses nothing). It returns the ids, what
// to remember next, and the re-homed inputs with the source each id came from.
func assignContextIDs(in []idInput, loaded, broken map[string]bool, known []KnownContext, hasState func(ContextID) bool, derive func(source, name string, hexLen int) ContextID) ([]ContextID, []KnownContext, map[int]string) {
	remembered := make(map[sourceName]ContextID, len(known))
	for _, k := range known {
		if _, dup := remembered[sourceName{k.Source, k.Name}]; !dup {
			remembered[sourceName{k.Source, k.Name}] = k.ID
		}
	}
	ids := make([]ContextID, len(in))
	taken := map[ContextID]bool{}
	claimed := map[sourceName]bool{}
	for i, c := range in {
		sn := sourceName{c.source, c.name}
		if id, ok := remembered[sn]; ok && !taken[id] {
			ids[i] = id
			taken[id] = true
			claimed[sn] = true
		}
	}

	held := maps.Clone(broken)
	if held == nil {
		held = map[string]bool{}
	}
	live, anyClaimed := map[string]bool{}, map[string]bool{}
	for _, k := range known {
		if !loaded[k.Source] {
			continue
		}
		live[k.Source] = live[k.Source] || !k.Retired
		anyClaimed[k.Source] = anyClaimed[k.Source] || claimed[sourceName{k.Source, k.Name}]
	}
	for src := range live {
		if live[src] && !anyClaimed[src] {
			held[src] = true
		}
	}

	var orphans, kept []KnownContext
	for _, k := range known {
		switch {
		case claimed[sourceName{k.Source, k.Name}] || taken[k.ID]:
		case held[k.Source]:
			if loaded[k.Source] {
				k.Emptied = true
			}
			kept = append(kept, k)
			taken[k.ID] = true
		case k.Retired || k.Emptied || loaded[k.Source]:
			if hasState(k.ID) {
				k.Retired = true
				kept = append(kept, k)
				taken[k.ID] = true
			}
		default:
			orphans = append(orphans, k)
			taken[k.ID] = true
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
			rehomed[i] = k.Source
			continue
		}
		if !hasState(k.ID) && k.ID == derive(k.Source, k.Name, idHexLen) {
			delete(taken, k.ID)
			continue
		}
		unclaimed = append(unclaimed, k)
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
