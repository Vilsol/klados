// Command notices writes the licences of everything that is in a klados product
// into one file, and fails when one of them does not go with a program that is
// handed out under Apache-2.0. It needs no network.
//
//	go run ./build/notices klados          # after `pnpm build`, which says what is in the web app
//	go run ./build/notices klados-server
//	go run ./build/notices klados-native
//
// The file is built into the binary, where the app shows it, and each package has
// it as well. What counts is what is linked: the Go packages of the binary on
// each system it is for, and the npm packages with something in frontend/dist.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type product struct {
	dir   string // of its Go module
	goos  []string
	tags  string
	web   bool
	out   string
	extra []component
}

var products = map[string]product{
	"klados": {
		dir: ".", goos: []string{"linux", "darwin", "windows"}, tags: "production", web: true,
		out: "frontend/dist/third-party-notices.txt",
	},
	"klados-server": {
		dir: ".", goos: []string{"linux"}, tags: "headless", web: true,
		out: "frontend/dist/third-party-notices.txt",
	},
	"klados-native": {
		dir: "internal/native", goos: []string{"linux"},
		out: "internal/native/notices/text/third-party-notices.txt",
		extra: []component{
			{Name: "Inter", License: "OFL-1.1", Source: "https://github.com/rsms/inter", files: []string{"internal/native/fonts/LICENSE-Inter.txt"}},
			{Name: "JetBrains Mono", License: "OFL-1.1", Source: "https://github.com/JetBrains/JetBrainsMono", files: []string{"internal/native/fonts/LICENSE-JetBrainsMono.txt"}},
			{Name: "Lucide", License: "ISC", Source: "https://github.com/lucide-icons/lucide", files: []string{"internal/native/widgets/tmpl/LICENSE-Lucide.txt"}},
		},
	},
}

// component is one thing that somebody else made.
type component struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	License string   `json:"license"` // SPDX, what the author says or what the texts are
	Texts   []string `json:"texts"`
	Source  string   `json:"-"`
	Notes   []string `json:"-"`
	files   []string
}

func main() {
	modfile := flag.String("modfile", "", "go.mod to build the product with instead of its own, as an absolute path")
	flag.Parse()
	p, ok := products[flag.Arg(0)]
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: go run ./build/notices [-modfile file] klados | klados-server | klados-native")
		os.Exit(2)
	}
	if err := run(flag.Arg(0), p, *modfile); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

func run(name string, p product, modfile string) error {
	all, err := goComponents(p, modfile)
	if err != nil {
		return err
	}
	if p.web {
		web, err := webComponents("frontend/third-party.json")
		if err != nil {
			return err
		}
		all = append(all, web...)
	}
	for _, c := range p.extra {
		if c.Texts, err = readAll(c.files); err != nil {
			return err
		}
		all = append(all, c)
	}

	own, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}
	var problems []error
	for i := range all {
		problems = append(problems, all[i].check(string(own)))
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}

	var out bytes.Buffer
	write(&out, name, all)
	if err := os.MkdirAll(filepath.Dir(p.out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p.out, out.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d components of others in %s\n", p.out, len(all), name)
	return nil
}

var licenceFile = regexp.MustCompile(`(?i)^(un)?(licen[cs]e|copying|copyright|notice|patents|third[-_]party)([-._].*)?$`)

func goComponents(p product, modfile string) ([]component, error) {
	type module struct {
		Path, Version, Dir string
		Main               bool
		Replace            *struct{ Path, Version string }
	}
	files := map[string][]string{} // by module path
	modules := map[string]module{}
	for _, goos := range p.goos {
		args := []string{"list", "-deps", "-json=Dir,Module,EmbedFiles", "-tags", p.tags}
		if modfile != "" {
			args = append(args, "-modfile", modfile)
		}
		cmd := exec.Command("go", append(args, ".")...)
		cmd.Dir = p.dir
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=1")
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", goos, err)
		}
		for dec := json.NewDecoder(bytes.NewReader(out)); ; {
			var pkg struct {
				Dir        string
				Module     *module
				EmbedFiles []string
			}
			if err := dec.Decode(&pkg); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, err
			}
			m := pkg.Module
			if m == nil || strings.HasPrefix(m.Path, "github.com/Vilsol/klados") {
				continue
			}
			modules[m.Path] = *m
			dirs := []string{pkg.Dir}
			for _, f := range pkg.EmbedFiles {
				dirs = append(dirs, filepath.Dir(filepath.Join(pkg.Dir, f)))
			}
			for _, dir := range dirs {
				found, err := licencesUp(dir, m.Dir)
				if err != nil {
					return nil, err
				}
				files[m.Path] = append(files[m.Path], found...)
			}
		}
	}

	var out []component
	for path, m := range modules {
		slices.Sort(files[path])
		texts, err := readAll(slices.Compact(files[path]))
		if err != nil {
			return nil, err
		}
		c := component{Name: path, Version: m.Version, Texts: texts,
			Source: "https://proxy.golang.org/" + escape(path) + "/@v/" + escape(m.Version) + ".zip"}
		if m.Replace != nil {
			c.Notes = []string{"changed for klados, see the patches in its repository"}
		}
		out = append(out, c)
	}

	env, err := exec.Command("go", "env", "GOROOT", "GOVERSION").Output()
	if err != nil {
		return nil, err
	}
	root, version, _ := strings.Cut(strings.TrimSpace(string(env)), "\n")
	texts, err := readAll([]string{filepath.Join(strings.TrimSpace(root), "LICENSE")})
	if err != nil {
		return nil, err
	}
	version = strings.TrimSpace(version)
	return append(out, component{Name: "Go", Version: version, Texts: texts, Source: "https://go.dev/dl/" + version + ".src.tar.gz"}), nil
}

// licencesUp are the licence files of dir and of what it lies in, up to root.
func licencesUp(dir, root string) ([]string, error) {
	var out []string
	for ; strings.HasPrefix(dir, root); dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !e.IsDir() && licenceFile.MatchString(e.Name()) && filepath.Ext(e.Name()) != ".go" {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
	}
	return out, nil
}

// escape writes a module path or version as the module proxy has it.
func escape(s string) string {
	return regexp.MustCompile(`[A-Z]`).ReplaceAllStringFunc(s, func(c string) string { return "!" + strings.ToLower(c) })
}

// webComponents reads what frontend/scripts/third-party.mjs left of the last build.
func webComponents(file string) ([]component, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w (`pnpm build` in frontend/ writes it)", err)
	}
	var out []component
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	for i := range out {
		c := &out[i]
		base := c.Name[strings.LastIndex(c.Name, "/")+1:]
		c.Source = "https://registry.npmjs.org/" + c.Name + "/-/" + base + "-" + c.Version + ".tgz"
	}
	return out, nil
}

func readAll(files []string) ([]string, error) {
	var out []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, string(data))
	}
	return out, nil
}

const intro = `Software of others in %s
%s

klados itself is licensed under the Apache License, Version 2.0. It contains the
software below, each under its own licence. The list says what each is, under
which licence and where its source code is; the texts of the licences follow.

`

func write(w io.Writer, name string, all []component) {
	slices.SortFunc(all, func(a, b component) int {
		return strings.Compare(strings.ToLower(a.Name)+" "+a.Version, strings.ToLower(b.Name)+" "+b.Version)
	})
	fmt.Fprintf(w, intro, name, strings.Repeat("=", len("Software of others in ")+len(name)))
	users := map[string][]string{} // of a text
	var texts []string
	for _, c := range all {
		title := strings.TrimSpace(c.Name + " " + c.Version)
		fmt.Fprintf(w, "%s\n    %s\n    %s\n", title, c.License, c.Source)
		for _, n := range c.Notes {
			fmt.Fprintf(w, "    %s\n", n)
		}
		for _, t := range c.Texts {
			t = strings.TrimSpace(strings.ReplaceAll(t, "\r\n", "\n"))
			if users[t] == nil {
				texts = append(texts, t)
			}
			if !slices.Contains(users[t], title) {
				users[t] = append(users[t], title)
			}
		}
	}
	for _, t := range texts {
		fmt.Fprintf(w, "\n%s\n%s\n%s\n\n%s\n", strings.Repeat("=", 80), strings.Join(users[t], "\n"), strings.Repeat("-", 80), t)
	}
}
