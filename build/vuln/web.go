package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// tree is a package of `pnpm list --json`.
type tree struct {
	Version              string
	Dependencies         map[string]tree
	OptionalDependencies map[string]tree
}

// web asks the registry about every npm package that the web app has at run
// time, from the lock file.
func web(ctx context.Context, registry string) ([]found, error) {
	cmd := exec.CommandContext(ctx, "pnpm", "list", "--recursive", "--prod", "--depth", "Infinity", "--lockfile-only", "--json")
	cmd.Stderr = os.Stderr
	list, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("pnpm list: %w", err)
	}
	var workspace []tree
	if err := json.Unmarshal(list, &workspace); err != nil {
		return nil, fmt.Errorf("pnpm list: %w", err)
	}
	packages := map[string][]string{}
	for _, t := range workspace {
		t.addTo(packages)
	}
	return advisories(ctx, registry, packages)
}

func (t tree) addTo(packages map[string][]string) {
	for _, dependencies := range []map[string]tree{t.Dependencies, t.OptionalDependencies} {
		for name, d := range dependencies {
			// klados' own are links to their folders.
			if d.Version != "" && d.Version[0] >= '0' && d.Version[0] <= '9' && !slices.Contains(packages[name], d.Version) {
				packages[name] = append(packages[name], d.Version)
			}
			d.addTo(packages)
		}
	}
}

func advisories(ctx context.Context, registry string, packages map[string][]string) ([]found, error) {
	body, err := json.Marshal(packages)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registry+"/-/npm/v1/security/advisories/bulk", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	answer, err := ask(req)
	if err != nil {
		return nil, err
	}
	var known map[string][]struct {
		ID              int
		URL             string
		Title, Severity string
		Vulnerable      string `json:"vulnerable_versions"`
	}
	if err := json.Unmarshal(answer, &known); err != nil {
		return nil, fmt.Errorf("the npm registry answered what cannot be read: %w", err)
	}
	var out []found
	for _, name := range slices.Sorted(maps.Keys(known)) {
		for _, a := range known[name] {
			id := a.URL[strings.LastIndexByte(a.URL, '/')+1:] // GHSA-…
			if id == "" {
				id = "npm-" + strconv.Itoa(a.ID)
			}
			out = append(out, found{
				id: id, part: "web", what: a.Title + " (" + a.Severity + "): " + name + "@" + strings.Join(packages[name], ", "),
				fix: "a version outside of " + a.Vulnerable, how: a.URL,
			})
		}
	}
	return out, nil
}
