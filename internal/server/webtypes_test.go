package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

var update = flag.Bool("update", false, "write the types of the web app")

const (
	module = "github.com/Vilsol/klados/"
	webAPI = "frontend/src/api/"
	notice = "// Generated from the Go types by `mise run generate:web-types`. DO NOT EDIT.\n" +
		"// What a type and its fields mean is written at the Go type of the same name.\n\n"
)

// The types of the web app for the JSON in klados' RPCs are those that the
// handlers of this package write and read: api/rpc.ts says what is in each
// `bytes *_json` field, and api/<Go package>/models.ts has the types.
func TestWebTypes(t *testing.T) {
	root := filepath.Join("..", "..")
	w := &webTypes{t: t, models: map[*types.Package]map[string]string{}}
	want := map[string]string{webAPI + "rpc.ts": w.rpcs(checkedServer(t, root))}
	for pkg, decls := range w.models {
		var text strings.Builder
		for _, name := range slices.Sorted(maps.Keys(decls)) {
			text.WriteString("\n" + decls[name])
		}
		want[webAPI+pkg.Path()+"/models.ts"] = tsFile(text.String(), pkg.Path())
	}
	testza.AssertNoError(t, filepath.WalkDir(filepath.Join(root, webAPI), func(file string, d fs.DirEntry, err error) error {
		if name, _ := filepath.Rel(root, file); d != nil && d.Name() == "models.ts" && want[filepath.ToSlash(name)] == "" {
			want[filepath.ToSlash(name)] = "" // of a package that no RPC has a type of any more
		}
		return err
	}))
	for name, text := range want {
		file := filepath.Join(root, name)
		got, _ := os.ReadFile(file)
		switch {
		case string(got) == text:
		case !*update:
			t.Errorf("%s is not what the Go types are now; run: mise run generate:web-types", name)
		case text == "":
			testza.AssertNoError(t, os.Remove(file))
		default:
			testza.AssertNoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
			testza.AssertNoError(t, os.WriteFile(file, []byte(text), 0o644))
		}
	}
}

type checked struct {
	files []*ast.File
	info  *types.Info
}

// checkedServer is this package with its types; those it imports come from the
// go command's build cache.
func checkedServer(t *testing.T, root string) checked {
	list := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-json=ImportPath,Export,Dir,GoFiles", "./internal/server")
	list.Dir, list.Env = root, userEnv
	var stderr bytes.Buffer
	list.Stderr = &stderr
	out, err := list.Output()
	testza.AssertNoError(t, err, stderr.String())

	type pkg struct {
		ImportPath, Export, Dir string
		GoFiles                 []string
	}
	exports, self := map[string]string{}, pkg{}
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		self = pkg{} // the last is the package itself
		testza.AssertNoError(t, dec.Decode(&self))
		exports[self.ImportPath] = self.Export
	}
	fset, c := token.NewFileSet(), checked{info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}}}
	for _, name := range self.GoFiles {
		file, err := parser.ParseFile(fset, filepath.Join(self.Dir, name), nil, 0)
		testza.AssertNoError(t, err)
		c.files = append(c.files, file)
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })}
	_, err = conf.Check(self.ImportPath, fset, c.files, c.info)
	testza.AssertNoError(t, err)
	return c
}

type webTypes struct {
	t      *testing.T
	models map[*types.Package]map[string]string // declarations by package and name
}

// rpcs is rpc.ts. A handler says what is in a field in one of three ways:
// jsonResponse(v), json.Unmarshal(req.GetXJson(), &v) and
// res.XJson, err = json.Marshal(v). Of any other field the type is unknown.
func (w *webTypes) rpcs(server checked) string {
	typeOf := func(e ast.Expr) types.Type { return server.info.Types[e].Type }
	results := map[string]string{} // by RPC
	fields := map[string]string{}  // by message and field
	var rpcs []*types.Func
	set := func(m map[string]string, key string, t types.Type) {
		text := w.ts(t)
		if old := cmp.Or(m[key], text); old != text {
			w.t.Errorf("%s is both %s and %s", key, old, text)
		}
		m[key] = text
	}
	for _, file := range server.files {
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			obj := server.info.Defs[fn.Name].(*types.Func)
			if isRPC(obj) {
				rpcs = append(rpcs, obj)
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					switch types.ExprString(n.Fun) {
					case "jsonResponse":
						set(results, rpcName(obj), typeOf(n.Args[0]))
					case "json.Unmarshal":
						from, ok := n.Args[0].(*ast.CallExpr)
						if !ok {
							break
						}
						if get, ok := from.Fun.(*ast.SelectorExpr); ok && isMessage(typeOf(get.X)) {
							set(fields, messageField(typeOf(get.X), strings.TrimPrefix(get.Sel.Name, "Get")), deref(typeOf(n.Args[1])))
						}
					}
				case *ast.AssignStmt:
					to, ok := n.Lhs[0].(*ast.SelectorExpr)
					if !ok || !isMessage(typeOf(to.X)) {
						break
					}
					if call, ok := n.Rhs[0].(*ast.CallExpr); ok && types.ExprString(call.Fun) == "json.Marshal" {
						set(fields, messageField(typeOf(to.X), to.Sel.Name), typeOf(call.Args[0]))
					}
				}
				return true
			})
		}
	}

	services := map[string][]string{}
	for _, rpc := range rpcs {
		var in []string
		sig := rpc.Signature()
		for _, m := range []types.Type{sig.Params().At(1).Type(), sig.Results().At(0).Type()} {
			for f := range deref(m).Underlying().(*types.Struct).Fields() {
				if !strings.HasSuffix(f.Name(), "Json") || f.Type().String() != "[]byte" {
					continue
				}
				is := fields[messageField(m, f.Name())]
				if f.Name() == "ResultJson" {
					is = results[rpcName(rpc)]
				}
				in = append(in, lowerFirst(f.Name())+": "+cmp.Or(is, "unknown"))
			}
		}
		if len(in) > 0 {
			service, name, _ := strings.Cut(rpcName(rpc), ".")
			services[service] = append(services[service], fmt.Sprintf("  %s: {%s};\n", lowerFirst(name), strings.Join(in, "; ")))
		}
	}
	var text strings.Builder
	for _, name := range slices.Sorted(maps.Keys(services)) {
		slices.Sort(services[name])
		fmt.Fprintf(&text, "\nexport interface %s {\n%s}\n", name, strings.Join(services[name], ""))
	}
	return tsFile(text.String(), ".")
}

// ts is what JSON has of a value of the type t.
func (w *webTypes) ts(t types.Type) string {
	switch t := types.Unalias(t).(type) {
	case *types.Pointer:
		return orNull(w.ts(t.Elem()))
	case *types.Slice:
		if t.Elem() == types.Typ[types.Byte] {
			return "string | null"
		}
		elem := w.ts(t.Elem())
		switch t.Elem().Underlying().(type) {
		case *types.Pointer, *types.Map:
			elem = strings.TrimSuffix(elem, " | null") // no list of klados has a nil among others
		}
		return orNull(array(elem))
	case *types.Array:
		return array(w.ts(t.Elem()))
	case *types.Map:
		return orNull("Record<string, " + w.ts(t.Elem()) + ">")
	case *types.Interface:
		return "unknown"
	case *types.Struct:
		return "{" + strings.Join(w.fields(t), " ") + "}"
	case *types.Basic:
		switch {
		case t.Info()&types.IsBoolean != 0:
			return "boolean"
		case t.Info()&types.IsNumeric != 0:
			return "number"
		case t.Info()&types.IsString != 0:
			return "string"
		}
	case *types.Named:
		return w.named(t)
	}
	w.t.Errorf("no type for the web app: %s", t)
	return "never"
}

func (w *webTypes) named(t *types.Named) string {
	pkg, name := t.Obj().Pkg(), t.Obj().Name()
	marshals := true
	switch t.String() {
	case "time.Time":
		return "string"
	case "encoding/json.RawMessage":
		return "unknown"
	case module + "internal/metrics.MetricsCapability": // only without a password in the URL
		marshals = false
	}
	for _, method := range []string{"MarshalJSON", "MarshalText"} {
		if marshals && types.NewMethodSet(types.NewPointer(t)).Lookup(nil, method) != nil {
			w.t.Errorf("%s writes its own JSON: say here what that is", t)
		}
	}
	st, isStruct := t.Underlying().(*types.Struct)
	values := constants(t)
	if !isStruct && len(values) == 0 {
		return w.ts(t.Underlying())
	}
	if !strings.HasPrefix(pkg.Path(), module) || t.TypeArgs().Len() > 0 {
		return w.ts(t.Underlying())
	}
	if w.models[pkg] == nil {
		w.models[pkg] = map[string]string{}
	}
	if _, ok := w.models[pkg][name]; !ok {
		w.models[pkg][name] = "" // it may contain itself
		if isStruct {
			w.models[pkg][name] = fmt.Sprintf("export interface %s {\n  %s\n}\n", name, strings.Join(w.fields(st), "\n  "))
		} else {
			w.models[pkg][name] = fmt.Sprintf("export const %s = {\n  %s,\n} as const;\nexport type %[1]s = (typeof %[1]s)[keyof typeof %[1]s];\n", name, strings.Join(values, ",\n  "))
		}
	}
	return "<" + pkg.Path() + ">." + name
}

func (w *webTypes) fields(st *types.Struct) []string {
	var out []string
	for i := range st.NumFields() {
		f := st.Field(i)
		tag := reflect.StructTag(st.Tag(i)).Get("json")
		name, options, _ := strings.Cut(tag, ",")
		if f.Embedded() && name == "" {
			out = append(out, w.fields(deref(f.Type()).Underlying().(*types.Struct))...)
			continue
		}
		if !f.Exported() || tag == "-" {
			continue
		}
		name, is, optional := cmp.Or(name, f.Name()), "", ""
		if o, ok := f.Type().(*types.Named); ok && o.Origin().String() == module+"internal/config.Optional[T any]" {
			optional, is = "?", orNull(w.ts(o.TypeArgs().At(0))) // left out: as it is; null: cleared
		} else if is = w.ts(f.Type()); strings.Contains(options, "omitempty") || strings.Contains(options, "omitzero") {
			optional, is = "?", strings.TrimSuffix(is, " | null")
		}
		if !token.IsIdentifier(name) && !token.IsKeyword(name) {
			name = strconv.Quote(name)
		}
		out = append(out, name+optional+": "+is+";")
	}
	return out
}

var reference = regexp.MustCompile(`<([^<>\s]+)>\.`)

// tsFile is a file of declarations in the folder dir of api, with the imports
// that its references to types of other packages need.
func tsFile(text, dir string) string {
	from := map[string]string{}
	text = reference.ReplaceAllStringFunc(text, func(ref string) string {
		pkg := reference.FindStringSubmatch(ref)[1]
		if pkg == dir {
			return ""
		}
		from[pkg] = path.Base(pkg)
		return path.Base(pkg) + "."
	})
	imports := ""
	for _, pkg := range slices.Sorted(maps.Keys(from)) {
		rel, _ := filepath.Rel(dir, pkg)
		if !strings.HasPrefix(rel, ".") {
			rel = "./" + rel
		}
		imports += fmt.Sprintf("import type * as %s from %q;\n", from[pkg], filepath.ToSlash(rel)+"/models")
	}
	if imports == "" {
		text = strings.TrimPrefix(text, "\n")
	}
	return notice + imports + text
}

func constants(t *types.Named) []string {
	var out []string
	if t.Obj().Pkg() == nil {
		return nil
	}
	scope := t.Obj().Pkg().Scope()
	for _, name := range scope.Names() {
		if c, ok := scope.Lookup(name).(*types.Const); ok && types.Identical(c.Type(), t) {
			out = append(out, name+": "+c.Val().ExactString())
		}
	}
	return out
}

func isRPC(fn *types.Func) bool {
	sig := fn.Signature()
	return sig.Recv() != nil && fn.Exported() && sig.Params().Len() == 2 && sig.Results().Len() == 2 &&
		isMessage(sig.Params().At(1).Type()) && isMessage(sig.Results().At(0).Type())
}

func isMessage(t types.Type) bool {
	n, ok := deref(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == module+"gen/klados/v1"
}

func rpcName(fn *types.Func) string {
	recv := fn.Signature().Recv()
	if recv == nil {
		return fn.Name()
	}
	return strings.TrimSuffix(deref(recv.Type()).(*types.Named).Obj().Name(), "Handler") + "Service." + fn.Name()
}

func messageField(message types.Type, field string) string {
	return deref(message).(*types.Named).Obj().Name() + "." + field
}

func deref(t types.Type) types.Type {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		return p.Elem()
	}
	return types.Unalias(t)
}

func orNull(ts string) string { return strings.TrimSuffix(ts, " | null") + " | null" }

func array(ts string) string {
	if strings.Contains(ts, "|") {
		return "(" + ts + ")[]"
	}
	return ts + "[]"
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }
