// Command vuln fails for a known vulnerability in what klados calls:
//
//	go run ./build/vuln           # the three Go programs
//	go run ./build/vuln native    # one of server, desktop, native, web
//
// For the Go programs it runs govulncheck, which counts only functions that can be
// reached. It fetches the list of all modules from vuln.go.dev and then
// vulnerabilities by their number, and sends nothing.
//
// The npm packages of the web app are looked up only when it is named, because the
// npm registry gets their names and versions for that. It gets nothing else:
// `pnpm audit` would send the folders of the workspace and who depends on whom.
//
// allowed.txt has those that wait for a fix. Without a network there is no
// answer, which is a failure in CI alone.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const (
	database = "https://vuln.go.dev"
	registry = "https://registry.npmjs.org"
	allowed  = "build/vuln/allowed.txt"
)

// found is a vulnerability in one part of klados.
type found struct {
	id, part, what, fix, how string
}

var parts = map[string]func(context.Context) ([]found, error){
	// With the tags of their releases.
	"server":  goProgram("server", ".", "headless"),
	"desktop": goProgram("desktop", ".", "production"),
	"native":  native,
	"web":     func(ctx context.Context) ([]found, error) { return web(ctx, registry) },
}

func main() {
	names := os.Args[1:]
	if len(names) == 0 {
		names = []string{"server", "desktop", "native"}
	}
	if err := run(names); err != nil {
		fmt.Fprintln(os.Stderr, "vuln:", err)
		os.Exit(1)
	}
}

func run(names []string) error {
	text, err := os.ReadFile(allowed)
	if err != nil {
		return err
	}
	waits, err := parseAllowed(string(text))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var all []found
	var unknown []string
	for _, name := range names {
		check := parts[name]
		if check == nil {
			return fmt.Errorf("no part of klados is called %q", name)
		}
		got, err := check(ctx)
		if off := (offline{}); errors.As(err, &off) && os.Getenv("CI") == "" {
			unknown = append(unknown, name)
			fmt.Printf("%s: NOT CHECKED, there is no network: %v\n", name, off.err)
			continue
		} else if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Printf("%s: checked\n", name)
		all = append(all, got...)
	}
	report, bad := judge(all, waits, time.Now())
	fmt.Print(report)
	switch {
	case bad > 0:
		return fmt.Errorf("%d known vulnerabilities; update what has them, or let one wait in %s", bad, allowed)
	case len(unknown) > 0:
		fmt.Println("vulnerabilities of", strings.Join(unknown, ", "), "are not known: this needs a network")
	}
	return nil
}

// offline is that nobody answered.
type offline struct{ err error }

func (o offline) Error() string { return o.err.Error() }

// wait is a line of allowed.txt.
type wait struct {
	until time.Time
	why   string
}

func parseAllowed(text string) (map[string]wait, error) {
	out := map[string]wait{}
	lines := bufio.NewScanner(strings.NewReader(text))
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		id, rest, _ := strings.Cut(line, " ")
		day, why, _ := strings.Cut(strings.TrimSpace(rest), " ")
		until, err := time.Parse(time.DateOnly, day)
		if why = strings.TrimSpace(why); err != nil || why == "" {
			return nil, fmt.Errorf("%s: %q is not: number, date as 2027-01-31, reason", allowed, line)
		}
		out[id] = wait{until: until, why: why}
	}
	return out, lines.Err()
}

// judge says what was found, each once, and how much of it may not wait.
func judge(all []found, waits map[string]wait, now time.Time) (string, int) {
	var b strings.Builder
	bad := 0
	in := map[string][]string{}
	for _, f := range all {
		if !slices.Contains(in[f.id], f.part) {
			in[f.id] = append(in[f.id], f.part)
		}
	}
	for _, f := range all {
		if in[f.id][0] != f.part {
			continue
		}
		verdict := "VULNERABLE"
		// The day itself is the last one.
		if w, ok := waits[f.id]; ok && now.Before(w.until.AddDate(0, 0, 1)) {
			verdict = "waits until " + w.until.Format(time.DateOnly) + " (" + w.why + ")"
		} else {
			bad++
			if ok {
				verdict += ", waited until " + w.until.Format(time.DateOnly)
			}
		}
		fmt.Fprintf(&b, "%s in %s: %s\n    %s, fixed in %s\n    %s\n", f.id, strings.Join(in[f.id], ", "), verdict, f.what, cmp.Or(f.fix, "no version yet"), f.how)
	}
	return b.String(), bad
}

func goProgram(part, dir, tags string, env ...string) func(context.Context) ([]found, error) {
	return func(ctx context.Context) ([]found, error) {
		if err := answers(ctx, database+"/index/db.json"); err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, "govulncheck", "-C", dir, "-tags", tags, "-format", "json", ".")
		cmd.Env = append(os.Environ(), env...)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("govulncheck: %w", err)
		}
		return called(part, bytes.NewReader(out))
	}
}

func native(ctx context.Context) ([]found, error) {
	cmd := exec.CommandContext(ctx, "internal/native/workspace.sh")
	cmd.Stderr = os.Stderr
	work, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("internal/native/workspace.sh: %w", err)
	}
	return goProgram("native", "internal/native", "", "CGO_ENABLED=0", "GOWORK="+strings.TrimSpace(string(work)))(ctx)
}

// called reads what govulncheck writes: the vulnerable functions that the
// program reaches, one line for each vulnerability.
func called(part string, r io.Reader) ([]found, error) {
	type frame struct{ Module, Version, Package, Function, Receiver string }
	about := map[string]string{}
	var out []found
	for dec := json.NewDecoder(r); ; {
		var m struct {
			OSV     *struct{ ID, Summary string }
			Finding *struct {
				OSV   string
				Fixed string `json:"fixed_version"`
				Trace []frame
			}
		}
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("govulncheck wrote what cannot be read: %w", err)
		}
		if m.OSV != nil {
			about[m.OSV.ID] = m.OSV.Summary
		}
		f := m.Finding
		if f == nil || len(f.Trace) == 0 || f.Trace[0].Function == "" || slices.ContainsFunc(out, func(o found) bool { return o.id == f.OSV }) {
			continue // in a module or a package of which klados does not call the function
		}
		var how []string
		for _, t := range slices.Backward(f.Trace) {
			how = append(how, strings.TrimPrefix(t.Package+"."+strings.Trim(t.Receiver+"."+t.Function, ".*"), "github.com/Vilsol/klados/"))
		}
		at := f.Trace[0]
		out = append(out, found{
			id: f.OSV, part: part, fix: f.Fixed, what: about[f.OSV] + ": " + at.Module + "@" + at.Version,
			how: strings.Join(how, " → ") + ", https://pkg.go.dev/vuln/" + f.OSV,
		})
	}
}

func answers(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	_, err = ask(req)
	return err
}

func ask(req *http.Request) ([]byte, error) {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, offline{err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, offline{err}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return body, nil
}
