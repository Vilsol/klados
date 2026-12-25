// Package ui loads plugin UI templates (docs/PLUGIN_UI.md): it reads the
// template files a manifest's extensions.ui names, validates them in five
// passes and compiles every expression, and reports every problem with the
// place in the author's file. Nothing here evaluates or draws a template.
package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/plugin/types"
	uitypes "github.com/Vilsol/klados/internal/plugin/ui/types"
)

// Limits of the loader (sections 3.9, 4.5.7, 4.11, 5.6, 7.5).
const (
	MaxTemplateFile = 256 << 10
	MaxPluginBytes  = 2 << 20
	MaxExpressions  = 1_000
	// MaxPluginCompiles bounds the distinct expressions of a whole plugin,
	// so a plugin of many small templates cannot make a reload slow.
	MaxPluginCompiles = 10_000
	MaxIncludeDepth   = 4
	MaxRepeatDepth    = 2
	MaxImage          = 512 << 10
	// MaxTemplateFiles bounds a plugin's template and fragment files, and
	// maxDirEntries the files of any kind beside them.
	MaxTemplateFiles = 256
	maxDirEntries    = 10_000
	// MaxTemplateNodes bounds the maps, lists and values of a template with
	// its fragments expanded: four levels of includes can repeat a small
	// fragment millions of times.
	MaxTemplateNodes = 50_000
	// MaxFileProblems bounds the problems listed for one file, and
	// MaxProblems those of a plugin.
	MaxFileProblems = 100
	MaxProblems     = 1_000
	MinTick         = 5 * time.Second
	// Contributions per plugin (section 4.11).
	MaxPerObjectPerKind = 16
	MaxPages            = 8
	MaxOverviewCards    = 4
	MaxStatusBar        = 2
	MaxHeaderWidgets    = 1
)

// Input is what the loader reads from a plugin.
type Input struct {
	// Dir is the plugin's directory; every file is read through it and
	// cannot leave it.
	Dir      string
	Manifest *types.ManifestV1Json
	// OwnKey is the plugin's key under plugins (plugin.PluginKey).
	OwnKey string
	// App has every template of its root loaded as klados' own (package
	// builtin), in place of the plugin of the fields above. They may read and
	// do whatever klados may.
	App fs.FS
}

// App is the plugin of klados' own templates, a name that no manifest can have.
const App = "@klados"

// OfPlugin names the plugin behind a message about one of its templates; of
// klados' own it says nothing.
func OfPlugin(name string) string {
	if name == App {
		return ""
	}
	return " (plugin " + name + ")"
}

// Set is a plugin's loaded UI: the templates that passed every check, held
// inactive until the slots use them, and every problem found.
type Set struct {
	// Templates passed every check, in file order.
	Templates []*Template `json:"-"`
	// Files lists every template file with its outcome, for the plugin page.
	Files    []FileStatus `json:"files"`
	Problems []Problem    `json:"problems"`
	// Vocabulary is the ui/1.N this host knows.
	Vocabulary string `json:"vocabulary"`
	// Slots says of each template what a frontend shows before a panel is open.
	Slots []Slot `json:"slots,omitempty"`
}

// FileStatus is one template file on the plugin page.
type FileStatus struct {
	File     string `json:"file"`
	Slot     string `json:"slot,omitempty"`
	ID       string `json:"id,omitempty"`
	Loaded   bool   `json:"loaded"`
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
}

// Template is one validated template with every expression compiled.
type Template struct {
	File    string
	Slot    string
	ID      string
	GVR     string
	Version string
	// Doc is the template as the generated types read it. Includes are not
	// expanded in Doc: their fragment's expressions are in Exprs under the
	// include block's pointer + "/@<fragment>".
	Doc *uitypes.UiV1Json
	// Fragments are the fragments the template includes, by name.
	Fragments map[string]*uitypes.Fragment
	// Exprs holds every expression by its JSON pointer; a ${} part of a
	// text field is "<pointer>#<offset>".
	Exprs map[string]*Expr
	// Texts holds the text fields that interpolate, by pointer.
	Texts map[string]*Text
	// Queries holds the PromQL queries, by pointer.
	Queries map[string]*PromQL
	// Words holds the bare words given where a word or CEL is allowed (tone:
	// warn), by pointer.
	Words map[string]string
	// OwnKey is the plugin's key under plugins (Input.OwnKey).
	OwnKey string
	// Uses is what it does with the plugin's permissions.
	Uses []Use
	// Raw is the template as written (after fallbacks replaced blocks this
	// host lacks): maps, lists, and scalars that are string, bool,
	// json.Number or nil. Its pointers are the keys of Exprs, Texts and
	// Words. FragmentRaw holds each included fragment the same way.
	Raw         map[string]any
	FragmentRaw map[string]map[string]any
	overview    bool // it has an overview block
	// sources are the names of the data sources, those that others read before these,
	// and levels how many in a row read each other.
	sources []string
	levels  int
	strings messages

	planOnce sync.Once
	plan     *plan
}

// Errors reports whether any problem is an error.
func (s *Set) Errors() int {
	n := 0
	for _, p := range s.Problems {
		if p.Severity == SeverityError {
			n++
		}
	}
	return n
}

// Template finds a loaded template by slot and id, of one for several kinds
// that of the first.
func (s *Set) Template(slot, id string) *Template { return s.TemplateFor(slot, id, "") }

// TemplateFor finds a loaded template by slot and id, of one for several kinds
// that of gvr.
func (s *Set) TemplateFor(slot, id, gvr string) (found *Template) {
	if s == nil {
		return nil
	}
	for _, t := range s.Templates {
		if t.Slot == slot && t.ID == id {
			if t.GVR == gvr {
				return t
			}
			if found == nil {
				found = t
			}
		}
	}
	return found
}

// pluginLoad is the state of one plugin's load.
type pluginLoad struct {
	in       Input
	s        *schemas
	root     fs.FS
	cache    exprCache
	files    map[string]*tfile
	order    []string
	frags    map[string]map[string]*fragFile // fragments dir → name → fragment
	problems []Problem
	pages    map[string]bool
	ownKey   string
	total    int64
	// parsed are the expressions that includes were put into (parse).
	parsed map[string]parsed
	// repeated counts the expressions of templates for several kinds, but for the
	// first of these.
	repeated int
	// nfiles counts the files read, for MaxTemplateFiles.
	nfiles  int
	strings messages
}

// tfile is a template file after passes 1 and 2.
type tfile struct {
	rel  string
	src  []byte
	root *node
	slot string
	id   string
	// gvrs are the kinds it is for, as a template of its own each; one that is ""
	// for a slot that is about none.
	gvrs    []string
	version string
	fragDir string
	// broken: pass 1 or 2 found an error; the template is refused but its
	// well-formed parts are still checked.
	errors, warnings int
	unparsed         bool
	skip             bool
	schemaBad        map[string]bool
	said             []Problem
}

// fragFile is a fragment after passes 1 and 2.
type fragFile struct {
	file   string
	src    []byte
	root   *node
	params map[string]fragParam
	broken bool
	used   bool
	doc    *uitypes.Fragment

	lineCache []string
}

type fragParam struct {
	typ      string
	required bool
	def      string
}

// Load reads and checks a plugin's templates. A plugin without
// extensions.ui gets nil. It never fails as a whole: what cannot load is a
// problem in the result, and so is a mistake of the loader itself, which
// must not take klados down with it.
func Load(in Input) (set *Set) {
	defer func() {
		if r := recover(); r != nil {
			set = &Set{Problems: []Problem{{File: "manifest.json", Path: "/extensions/ui", Message: cutString(fmt.Sprintf("the templates cannot be loaded: %v", r), maxProblemText), Fix: "report this as a klados bug", Severity: SeverityError, Pass: 1}}}
		}
	}()
	set, _ = load(in)
	return set
}

// loadStats is what a load cost: the work the limits bound.
type loadStats struct {
	compiles int
	bytes    int64
}

func load(in Input) (*Set, loadStats) {
	if in.App != nil {
		in.Manifest = &types.ManifestV1Json{Name: App, Extensions: &types.Extensions{Ui: []string{"."}}}
	}
	if in.Manifest == nil || in.Manifest.Extensions == nil || len(in.Manifest.Extensions.Ui) == 0 {
		return nil, loadStats{}
	}
	s, err := loadSchemas()
	if err != nil {
		return &Set{Problems: []Problem{{File: "manifest.json", Message: "the template schema does not load: " + err.Error(), Severity: SeverityError, Pass: 2}}}, loadStats{}
	}
	p := &pluginLoad{in: in, s: s, files: map[string]*tfile{}, frags: map[string]map[string]*fragFile{}, pages: map[string]bool{}, ownKey: in.OwnKey}
	set := &Set{Vocabulary: fmt.Sprintf("ui/1.%d", s.vocabulary)}
	p.root = in.App
	if in.App == nil {
		root, err := os.OpenRoot(in.Dir)
		if err != nil {
			set.Problems = []Problem{{File: "manifest.json", Path: "/extensions/ui", Message: "the plugin directory cannot be read: " + err.Error(), Severity: SeverityError, Pass: 1}}
			return set, loadStats{}
		}
		defer root.Close()
		p.root = root.FS()
	}
	p.discover()
	p.loadStrings()
	for _, rel := range p.order {
		p.passes12(p.files[rel])
	}
	p.expandAll()
	p.plugin()
	for _, rel := range p.order {
		f := p.files[rel]
		if f.unparsed || f.skip {
			set.Files = append(set.Files, FileStatus{File: rel, Slot: f.slot, ID: f.id, Errors: f.errors, Warnings: f.warnings})
			continue
		}
		var all []*Template
		for i, gvr := range f.gvrs {
			if i > 0 && p.repeated > MaxPluginCompiles {
				n := f.root.get("kinds")
				p.add(Problem{File: rel, Line: n.line, Column: n.col, Path: "/kinds", Message: fmt.Sprintf("the plugin's templates for several kinds hold more than %d expressions, counted for each kind", MaxPluginCompiles), Fix: "name fewer kinds", Severity: SeverityError, Pass: 3})
				f.errors++
				break
			}
			t := p.walkTemplate(f, gvr)
			if t == nil {
				continue
			}
			if all = append(all, t); i > 0 {
				p.repeated += len(t.Exprs)
			}
		}
		loaded := f.errors == 0
		set.Files = append(set.Files, FileStatus{File: rel, Slot: f.slot, ID: f.id, Loaded: loaded, Errors: f.errors, Warnings: f.warnings})
		if !loaded {
			continue
		}
		for _, t := range all {
			set.Templates = append(set.Templates, t)
			set.Slots = append(set.Slots, t.slot())
		}
	}
	for _, dir := range sortedKeys(p.frags) {
		for _, name := range sortedKeys(p.frags[dir]) {
			fr := p.frags[dir][name]
			if !fr.used && !fr.broken {
				p.problems = append(p.problems, Problem{File: fr.file, Line: 1, Column: 1, Path: "/", Message: fmt.Sprintf("fragment %s is not included by any template", name), Fix: "include it with {include: " + name + "}, or delete it", Severity: SeverityWarning, Pass: 4})
			}
		}
	}
	p.locateManifest()
	sortProblems(p.problems)
	p.problems = mergeIncluded(p.problems)
	set.Problems = capProblems(p.problems)
	return set, loadStats{compiles: p.cache.compiles, bytes: p.total}
}

// locateManifest gives problems about manifest.json their line and column.
func (p *pluginLoad) locateManifest() {
	var root *node
	for i := range p.problems {
		pr := &p.problems[i]
		if pr.File != "manifest.json" || pr.Line != 0 || pr.Path == "" {
			continue
		}
		if root == nil {
			if fi, err := fs.Stat(p.root, "manifest.json"); err != nil || !fi.Mode().IsRegular() {
				return
			}
			f, err := p.root.Open("manifest.json")
			if err != nil {
				return
			}
			src, err := io.ReadAll(io.LimitReader(f, MaxTemplateFile))
			_ = f.Close()
			if err != nil {
				return
			}
			if root, _ = parseYAML(src); root == nil {
				return
			}
		}
		if n := root.at(strings.Split(strings.TrimPrefix(pr.Path, "/"), "/")); n != nil {
			pr.Line, pr.Column = n.line, n.col
		}
	}
}

func (p *pluginLoad) add(pr Problem) { p.problems = append(p.problems, pr) }

func (p *pluginLoad) hasWasm() bool {
	m := p.in.Manifest
	return m.Extensions != nil && m.Extensions.Enrichers != nil && m.Extensions.Enrichers.Wasm != ""
}

func (p *pluginLoad) flag(name string) bool {
	if p.in.App != nil {
		return true
	}
	perms := p.in.Manifest.Permissions
	if perms == nil {
		return false
	}
	var f *bool
	switch name {
	case "logs":
		f = perms.Logs
	case "exec":
		f = perms.Exec
	case "metrics":
		f = perms.Metrics
	case "events":
		f = perms.Events
	}
	return f != nil && *f
}

// verbs lists the verbs the manifest grants on a kind; nil when the kind is
// not listed.
func (p *pluginLoad) verbs(g schema.GroupVersionResource) []string {
	if p.in.App != nil {
		return []string{"get", "list", "watch", "create", "update", "patch", "delete"}
	}
	return manifestVerbs(p.in.Manifest, g)
}

// manifestVerbs lists the verbs a manifest declares on g: nil when it does
// not list g at all.
func manifestVerbs(m *types.ManifestV1Json, g schema.GroupVersionResource) []string {
	if m == nil {
		return nil
	}
	perms := m.Permissions
	if perms == nil {
		return nil
	}
	var out []string
	listed := false
	for _, r := range perms.Resources {
		group := r.Group
		if group == "core" {
			group = ""
		}
		if group == g.Group && r.Version == g.Version && r.Resource == g.Resource {
			listed = true
			for _, v := range r.Verbs {
				out = append(out, string(v))
			}
		}
	}
	if listed && out == nil {
		out = []string{}
	}
	return out
}

// discover lists the template files extensions.ui names: files, and the
// *.yaml directly inside listed directories; fragments/ beside them holds
// fragments.
func (p *pluginLoad) discover() {
	seen := map[string]bool{}
	add := func(rel, fragDir string) bool {
		if len(p.order) >= MaxTemplateFiles {
			p.add(Problem{File: rel, Message: fmt.Sprintf("the plugin has more than %d template files; this and the ones after it are ignored", MaxTemplateFiles), Fix: "remove templates the plugin does not need", Severity: SeverityError, Pass: 1})
			return false
		}
		seen[rel] = true
		p.order = append(p.order, rel)
		p.files[rel] = &tfile{rel: rel, fragDir: fragDir}
		return true
	}
	for i, entry := range p.in.Manifest.Extensions.Ui {
		mpath := fmt.Sprintf("/extensions/ui/%d", i)
		rel := path.Clean(filepath.ToSlash(entry))
		if !filepath.IsLocal(rel) {
			p.add(Problem{File: "manifest.json", Path: mpath, Message: fmt.Sprintf("%s leaves the plugin directory", entry), Fix: "name a file or directory inside the plugin, as ui/", Severity: SeverityError, Pass: 1})
			continue
		}
		fi, err := fs.Stat(p.root, rel)
		if err != nil {
			p.add(Problem{File: "manifest.json", Path: mpath, Message: fmt.Sprintf("%s cannot be read: %s", entry, rootError(err)), Fix: "create it, or fix the path", Severity: SeverityError, Pass: 1})
			continue
		}
		if seen[rel] {
			continue
		}
		if !fi.IsDir() {
			if !add(rel, path.Join(path.Dir(rel), "fragments")) {
				return
			}
			p.loadFragments(path.Join(path.Dir(rel), "fragments"))
			continue
		}
		seen[rel] = true
		entries, err := p.list(rel)
		if err != nil {
			p.add(Problem{File: "manifest.json", Path: mpath, Message: fmt.Sprintf("%s cannot be read: %s", entry, rootError(err)), Severity: SeverityError, Pass: 1})
			continue
		}
		for _, name := range entries {
			fr := path.Join(rel, name)
			switch {
			case strings.HasSuffix(name, ".yml"):
				p.add(Problem{File: fr, Message: "ignored: template files end in .yaml", Fix: "rename it to " + strings.TrimSuffix(name, ".yml") + ".yaml", Severity: SeverityWarning, Pass: 1})
			case strings.HasSuffix(name, ".yaml") && !seen[fr]:
				if !add(fr, path.Join(rel, "fragments")) {
					return
				}
			}
		}
		p.loadFragments(path.Join(rel, "fragments"))
	}
}

// list gives the names of the files of a directory, sorted.
func (p *pluginLoad) list(rel string) ([]string, error) {
	dir, err := p.root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var entries []fs.DirEntry
	if d, ok := dir.(fs.ReadDirFile); ok {
		entries, err = d.ReadDir(maxDirEntries + 1)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > maxDirEntries {
		return nil, fmt.Errorf("it holds more than %d files", maxDirEntries)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}

func rootError(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	if strings.Contains(err.Error(), "escapes from parent") || strings.Contains(err.Error(), "path escapes") {
		return "it is a link that leaves the plugin directory"
	}
	return err.Error()
}

// read reads one file through the plugin's root, within the size limits.
func (p *pluginLoad) read(rel string) ([]byte, *Problem) {
	if p.nfiles++; p.nfiles > MaxTemplateFiles {
		return nil, &Problem{File: rel, Message: fmt.Sprintf("is ignored: the plugin has more than %d template and fragment files", MaxTemplateFiles), Fix: "remove templates the plugin does not need", Severity: SeverityError, Pass: 1}
	}
	unreadable := func(err error) *Problem {
		return &Problem{File: rel, Message: "cannot be read: " + rootError(err), Fix: "keep templates inside the plugin directory as plain files", Severity: SeverityError, Pass: 1}
	}
	// Before it is opened: opening a named pipe waits for a writer.
	fi, err := fs.Stat(p.root, rel)
	if err != nil {
		return nil, unreadable(err)
	}
	if !fi.Mode().IsRegular() {
		return nil, &Problem{File: rel, Message: "is not a regular file", Severity: SeverityError, Pass: 1}
	}
	f, err := p.root.Open(rel)
	if err != nil {
		return nil, unreadable(err)
	}
	defer f.Close()
	if fi.Size() > MaxTemplateFile {
		return nil, &Problem{File: rel, Message: fmt.Sprintf("is %d KiB; a template file is at most %d KiB", fi.Size()>>10, MaxTemplateFile>>10), Fix: "split it into several templates or fragments", Severity: SeverityError, Pass: 1}
	}
	if p.total+fi.Size() > MaxPluginBytes {
		return nil, &Problem{File: rel, Message: fmt.Sprintf("the plugin's templates exceed %d MiB together", MaxPluginBytes>>20), Fix: "remove templates the plugin does not need", Severity: SeverityError, Pass: 1}
	}
	src, err := io.ReadAll(io.LimitReader(f, MaxTemplateFile+1))
	if err != nil {
		return nil, &Problem{File: rel, Message: "cannot be read: " + err.Error(), Severity: SeverityError, Pass: 1}
	}
	if len(src) > MaxTemplateFile {
		return nil, &Problem{File: rel, Message: fmt.Sprintf("is over %d KiB; a template file is at most %d KiB", MaxTemplateFile>>10, MaxTemplateFile>>10), Severity: SeverityError, Pass: 1}
	}
	p.total += int64(len(src))
	return src, nil
}

func (p *pluginLoad) loadFragments(dir string) {
	if _, done := p.frags[dir]; done {
		return
	}
	frags := map[string]*fragFile{}
	p.frags[dir] = frags
	entries, err := p.list(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			p.add(Problem{File: dir, Message: "cannot be read: " + rootError(err), Severity: SeverityError, Pass: 1})
		}
		return
	}
	for _, file := range entries {
		name, ok := strings.CutSuffix(file, ".yaml")
		if !ok {
			continue
		}
		rel := path.Join(dir, file)
		fr := &fragFile{file: rel, params: map[string]fragParam{}}
		frags[name] = fr
		src, prob := p.read(rel)
		if prob != nil {
			p.add(*prob)
			fr.broken = true
			continue
		}
		fr.src = src
		root, perr := parseYAML(src)
		if perr != nil {
			p.add(Problem{File: rel, Line: perr.line, Column: perr.col, Message: perr.msg, Fix: perr.fix, Severity: SeverityError, Pass: 1})
			fr.broken = true
			continue
		}
		fr.root = root
		if root.kind != mapNode {
			p.add(Problem{File: rel, Line: root.line, Column: root.col, Path: "/", Message: "a fragment is a map with schema, params, and blocks, value or action", Severity: SeverityError, Pass: 2})
			fr.broken = true
			continue
		}
		errs := p.schemaPass(rel, root, p.s.fragment, "", nil)
		if errs > 0 {
			fr.broken = true
		}
		if v, ok := root.get("schema").str(); ok {
			if _, minor, ok := parseVersion(v); ok && minor > p.s.vocabulary {
				fr.broken = true
			}
		}
		for _, k := range root.get("params").keysOrNil() {
			pn := root.get("params").get(k)
			fp := fragParam{typ: "any", required: true}
			if t, ok := pn.get("type").str(); ok {
				fp.typ = t
			}
			if r := pn.get("required"); r != nil {
				fp.required = r.boolean()
			}
			if d, ok := pn.get("default").str(); ok {
				fp.def = d
			}
			fr.params[k] = fp
		}
	}
}

// expandAll puts the values and actions of fragments where they are included. The
// fragments that have them are left as they are written.
func (p *pluginLoad) expandAll() {
	for _, dir := range sortedKeys(p.frags) {
		for _, name := range sortedKeys(p.frags[dir]) {
			if fr := p.frags[dir][name]; !fr.broken {
				p.expand(fr.file, p.frags[dir], fr.root.get("blocks"), p.s.at("/$defs/Blocks"), "Blocks", 1)
				fr.doc = decodeFragment(fr.root)
			}
		}
	}
	for _, rel := range p.order {
		if f := p.files[rel]; !f.unparsed {
			p.expand(rel, p.frags[f.fragDir], f.root, p.s.doc, "", 0)
		}
	}
}

func (n *node) keysOrNil() []string {
	if n == nil || n.kind != mapNode {
		return nil
	}
	return keysOf(n)
}

func (p *pluginLoad) fragment(fromFile, name string) *fragFile {
	f := p.files[fromFile]
	dir := ""
	if f != nil {
		dir = f.fragDir
	} else {
		dir = path.Dir(fromFile)
	}
	return p.frags[dir][name]
}

func (p *pluginLoad) fragmentNames(fromFile string) []string {
	f := p.files[fromFile]
	dir := path.Dir(fromFile)
	if f != nil {
		dir = f.fragDir
	}
	return sortedKeys(p.frags[dir])
}

// parseVersion reads ui/1 or ui/1.N.
func parseVersion(v string) (major, minor int, ok bool) {
	rest, found := strings.CutPrefix(v, "ui/")
	if !found {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(rest, "%d.%d", &major, &minor); err == nil {
		return major, minor, true
	}
	if _, err := fmt.Sscanf(rest, "%d", &major); err == nil && !strings.Contains(rest, ".") {
		return major, 0, true
	}
	return 0, 0, false
}

// substituteFallbacks replaces, in a file written for a newer vocabulary,
// every block this host does not know by its fallback (section 9.2).
func (s *schemas) substituteFallbacks(n *node, depth int) {
	if n == nil || depth > MaxDepth {
		return
	}
	switch n.kind {
	case seqNode:
		for i, it := range n.items {
			for range MaxDepth {
				fb := it.get("fallback")
				if fb == nil || fb.kind != mapNode || !s.unknownBlock(it) {
					break
				}
				it = fb
			}
			n.items[i] = it
			s.substituteFallbacks(it, depth+1)
		}
	case mapNode:
		for _, v := range n.vals {
			s.substituteFallbacks(v, depth+1)
		}
	}
}

// unknownBlock reports a map with a key no block takes.
func (s *schemas) unknownBlock(n *node) bool {
	props, _ := s.defs["Block"]["properties"].(map[string]any)
	for _, k := range n.keys {
		if _, ok := props[k.raw]; !ok && !strings.HasPrefix(k.raw, "x-") {
			return true
		}
	}
	return false
}

// passes12 parses a template (pass 1) and validates it against the schema
// (pass 2).
func (p *pluginLoad) passes12(f *tfile) {
	src, prob := p.read(f.rel)
	if prob != nil {
		p.add(*prob)
		f.unparsed = true
		f.errors++
		return
	}
	f.src = src
	root, perr := parseYAML(src)
	if perr != nil {
		p.add(Problem{File: f.rel, Line: perr.line, Column: perr.col, Message: perr.msg, Fix: perr.fix, Severity: SeverityError, Pass: 1})
		f.unparsed = true
		f.errors++
		return
	}
	if root.kind != mapNode {
		p.add(Problem{File: f.rel, Line: root.line, Column: root.col, Path: "/", Message: "a template is a map of fields", Fix: "start it with schema: ui/1.0, slot and id", Severity: SeverityError, Pass: 2})
		f.unparsed = true
		f.errors++
		return
	}
	if v, ok := root.get("schema").str(); ok {
		if major, minor, ok := parseVersion(v); ok && major == 1 && minor > p.s.vocabulary {
			p.s.substituteFallbacks(root, 0)
		}
	}
	f.root = root
	f.slot, _ = root.get("slot").str()
	f.id, _ = root.get("id").str()
	gvr, _ := root.get("gvr").str()
	f.gvrs = []string{gvr}
	if kinds := root.get("kinds"); kinds != nil && len(kinds.items) > 0 {
		f.gvrs = f.gvrs[:0]
		for _, k := range kinds.items {
			g, _ := k.str()
			f.gvrs = append(f.gvrs, g)
		}
	}
	f.version, _ = root.get("schema").str()
	bad := map[string]bool{}
	f.errors += p.schemaPass(f.rel, root, p.s.template, f.slot, bad)
	f.schemaBad = bad
}

// schemaPass validates root and records its problems; it returns the number
// of errors. A file that declares a newer vocabulary than this host has gets
// one problem naming what it uses, instead of one per unknown field.
func (p *pluginLoad) schemaPass(file string, root *node, sch *jsonschema.Schema, slot string, bad map[string]bool) int {
	errs := p.s.validate(root, sch, slot)
	newer := ""
	if v, ok := root.get("schema").str(); ok {
		major, minor, ok := parseVersion(v)
		switch {
		case ok && major > 1:
			p.add(Problem{File: file, Line: root.get("schema").line, Column: root.get("schema").col, Path: "/schema", Message: fmt.Sprintf("%s needs klados vocabulary %d; this klados has ui/1.%d", v, major, p.s.vocabulary), Fix: "update klados", Severity: SeverityError, Pass: 2})
			return 1
		case ok && minor > p.s.vocabulary:
			newer = fmt.Sprintf("1.%d", minor)
		}
	}
	n := 0
	var unknown []string
	for _, e := range errs {
		if newer != "" && (e.class == "unknown" || e.class == "oneof") {
			if e.key != "" {
				unknown = append(unknown, e.key)
			}
			continue
		}
		at := root.at(e.loc)
		target := at
		if e.key != "" {
			target = at.keyNode(e.key)
		}
		line, col := 0, 0
		if target != nil {
			line, col = target.line, target.col
		} else if at != nil {
			line, col = at.line, at.col
		}
		p.add(Problem{File: file, Line: line, Column: col, Path: e.path(), Message: e.msg, Fix: e.fix, Severity: SeverityError, Pass: 2})
		n++
		if bad != nil {
			bad[e.path()] = true
			bad[pointer(e.loc)] = true
		}
	}
	if newer != "" && (len(unknown) > 0 || n > 0) {
		slices.Sort(unknown)
		what := ""
		if len(unknown) > 0 {
			what = " (" + strings.Join(slices.Compact(unknown), ", ") + ")"
		}
		s := root.get("schema")
		p.add(Problem{File: file, Line: s.line, Column: s.col, Path: "/schema", Message: fmt.Sprintf("%s needs klados vocabulary %s%s; this klados has ui/1.%d", file, newer, what, p.s.vocabulary), Fix: "update klados", Severity: SeverityError, Pass: 2})
		n++
	}
	return n
}

// SlotLimits are how many templates of a slot a plugin may have.
var SlotLimits = map[string]int{"page": MaxPages, "overviewCard": MaxOverviewCards, "statusBar": MaxStatusBar, "headerWidget": MaxHeaderWidgets, "settings": 1}

// plugin runs the checks across templates: unique ids per slot, the
// contribution limits per plugin, and the manifest's data functions.
func (p *pluginLoad) plugin() {
	type slotID struct{ slot, id string }
	seen := map[slotID]string{}
	perKind := map[string]int{}
	perSlot := map[string]int{}
	for _, rel := range p.order {
		f := p.files[rel]
		if f.unparsed || f.slot == "" || f.id == "" {
			continue
		}
		if f.slot == "page" {
			p.pages[f.id] = true
		}
		if f.slot == "detailBanner" && p.in.App == nil {
			n := f.root.get("slot")
			p.add(Problem{File: rel, Line: n.line, Column: n.col, Path: "/slot", Message: "detailBanner is a slot of klados' own", Fix: "use a detailTab, or an overviewField", Severity: SeverityError, Pass: 4})
			f.errors++
			f.skip = true
			continue
		}
		k := slotID{f.slot, f.id}
		if first, dup := seen[k]; dup {
			n := f.root.get("id")
			p.add(Problem{File: rel, Line: n.line, Column: n.col, Path: "/id", Message: fmt.Sprintf("%s already has a %s template with id %s", first, f.slot, f.id), Fix: "give each template of a slot its own id", Severity: SeverityError, Pass: 4})
			f.errors++
			f.skip = true
			continue
		}
		seen[k] = rel
		if objectSlots[f.slot] {
			for _, gvr := range f.gvrs {
				if perKind[gvr]++; perKind[gvr] > MaxPerObjectPerKind && !f.skip {
					p.add(Problem{File: rel, Line: 1, Column: 1, Path: "/", Message: fmt.Sprintf("the plugin has more than %d per-object templates for %s", MaxPerObjectPerKind, gvr), Fix: "merge some into one tab", Severity: SeverityError, Pass: 4})
					f.errors++
					f.skip = true
				}
			}
		}
		if max, ok := SlotLimits[f.slot]; ok {
			perSlot[f.slot]++
			if perSlot[f.slot] > max {
				p.add(Problem{File: rel, Line: 1, Column: 1, Path: "/", Message: fmt.Sprintf("a plugin has at most %d %s %s", max, f.slot, plural(max, "template")), Fix: "remove one", Severity: SeverityError, Pass: 4})
				f.errors++
				f.skip = true
			}
		}
	}
	if p.in.Manifest.Extensions != nil {
		for i, d := range p.in.Manifest.Extensions.Data {
			mp := fmt.Sprintf("/extensions/data/%d", i)
			if d.Timeout != "" {
				if t, err := time.ParseDuration(d.Timeout); err == nil && t > 2*time.Second {
					p.add(Problem{File: "manifest.json", Path: mp + "/timeout", Message: fmt.Sprintf("data function %s has timeout %s; at most 2s is allowed", d.Name, d.Timeout), Fix: "write \"timeout\": \"2s\" or less", Severity: SeverityError, Pass: 4})
				}
			}
			if d.Refresh != nil {
				if t, err := time.ParseDuration(*d.Refresh); err == nil && t < 10*time.Second {
					p.add(Problem{File: "manifest.json", Path: mp + "/refresh", Message: fmt.Sprintf("data function %s has refresh %s; at least 10s is needed", d.Name, *d.Refresh), Fix: "write \"refresh\": \"10s\" or more", Severity: SeverityError, Pass: 4})
				}
			}
		}
	}
}

// walkTemplate runs passes 3 to 5 on one template, for one of its kinds, and
// returns it when it has no error.
func (p *pluginLoad) walkTemplate(f *tfile, gvr string) *Template {
	t := &Template{File: f.rel, Slot: f.slot, ID: f.id, GVR: gvr, Version: f.version, OwnKey: p.ownKey, strings: p.strings,
		Exprs: map[string]*Expr{}, Texts: map[string]*Text{}, Queries: map[string]*PromQL{}, Words: map[string]string{}}
	st := &tstate{p: p, s: p.s, slot: f.slot, gvr: gvr, id: f.id, tmpl: t, seen: map[string]bool{}, schemaBad: map[string]bool{},
		data: map[string]*node{}, views: map[string]string{}, tallies: map[string][]string{}, dialogs: map[string]bool{}, later: map[string]*later{}}
	for k := range f.schemaBad {
		st.schemaBad[f.rel+"\x00"+k] = true
	}
	root := f.root
	if d := root.get("data"); d != nil && d.kind == mapNode {
		for i, k := range d.keys {
			st.data[k.raw] = d.vals[i]
		}
	}
	if v := root.get("views"); v != nil && v.kind == mapNode {
		for i, k := range v.keys {
			g, _ := v.vals[i].get("gvr").str()
			if g == "" {
				g = "?"
			}
			st.views[k.raw] = g
			for _, kind := range []string{"facets", "sums"} {
				for _, name := range v.vals[i].get(kind).keysOrNil() {
					st.tallies[k.raw] = append(st.tallies[k.raw], kind+"."+name)
				}
			}
		}
	}
	for _, k := range root.get("dialogs").keysOrNil() {
		st.dialogs[k] = true
	}
	w := &tw{tstate: st, file: f.rel, src: f.src, root: root}
	if tick := root.get("tick"); tick != nil {
		st.tick = true
		w.minDuration(tick, []string{"tick"}, MinTick, "tick")
	}
	if f.slot == "listColumn" {
		for _, k := range []string{"data", "views", "let"} {
			if root.has(k) {
				w.keyProblem(root, k, nil, 4, SeverityError, fmt.Sprintf("a listColumn computes its cell for each object when it is listed, so it cannot declare %s", k), "read the object's fields and plugins."+p.ownKey+"; compute more in the plugin's enricher")
			}
		}
		// The columns are those of the kind, for every cluster and object.
		if root.has("when") {
			w.keyProblem(root, "when", nil, 4, SeverityError, "a listColumn has no when: a list has the same columns for every object", "give its value a when, which leaves the cell empty")
		}
		if l, _ := root.get("label").str(); strings.Contains(l, "${") || strings.HasPrefix(l, "$t:") {
			w.keyProblem(root, "label", nil, 4, SeverityError, "the label of a listColumn is plain text", "write a word; values go into the cells")
		}
		if gvr == "*" {
			w.keyProblem(root, "gvr", nil, 4, SeverityError, "a listColumn is for one kind", "write its GVR")
		}
	}
	if gvr == "*" && root.has("views") {
		w.keyProblem(root, "views", nil, 5, SeverityError, "a template for every kind (gvr: \"*\") may show only its own object, so it declares no views", "give the template one kind")
	}
	w.checkSettings(root)
	sc := w.panelScope(root)
	if l := root.get("let"); l != nil && l.kind == mapNode && f.slot != "listColumn" {
		sc = sc.withLets(keysOf(l))
	}
	w.visit(root, p.s.doc, "", nil, sc, "", "")
	w.sourceOrder()
	for _, file := range sortedKeys(st.later) {
		st.problems = append(st.problems, st.later[file].problem(file))
	}
	for _, pr := range st.problems {
		// What is wrong for every kind is said once.
		if slices.Contains(f.said, pr) {
			continue
		}
		f.said = append(f.said, pr)
		if pr.Severity == SeverityWarning {
			f.warnings++
		} else {
			f.errors++
		}
		p.add(pr)
	}
	if f.errors > 0 {
		return nil
	}
	doc, err := decodeTemplate(root)
	if err != nil {
		p.add(Problem{File: f.rel, Path: "/", Message: "the template passed every check but does not decode: " + err.Error(), Fix: "report this as a klados bug", Severity: SeverityError, Pass: 2})
		f.errors++
		return nil
	}
	t.Doc = doc
	t.Raw, _ = root.instance().(map[string]any)
	t.Fragments = map[string]*uitypes.Fragment{}
	t.FragmentRaw = map[string]map[string]any{}
	for name, fr := range p.frags[f.fragDir] {
		if fr.used && fr.doc != nil {
			t.Fragments[name] = fr.doc
			t.FragmentRaw[name], _ = fr.root.instance().(map[string]any)
		}
	}
	return t
}

func decodeTemplate(root *node) (*uitypes.UiV1Json, error) {
	js, err := json.Marshal(root.instance())
	if err != nil {
		return nil, err
	}
	var t uitypes.UiV1Json
	if err := json.Unmarshal(js, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func decodeFragment(root *node) *uitypes.Fragment {
	js, err := json.Marshal(root.instance())
	if err != nil {
		return nil
	}
	var f uitypes.Fragment
	if json.Unmarshal(js, &f) != nil {
		return nil
	}
	return &f
}
