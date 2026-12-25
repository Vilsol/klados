package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/author"
)

// webAssets is the built frontend, which has the page of the preview.
var webAssets fs.FS

func init() { pluginCmd.AddCommand(newPluginPreviewCmd()) }

type previewFlags struct {
	templates, objects    []string
	data                  map[string]string
	settings, state, view string
	tab, dialog           string
	readOnly, noWasm      bool
	logs, asJSON          bool
	serve                 string
}

func newPluginPreviewCmd() *cobra.Command {
	var f previewFlags
	cmd := &cobra.Command{
		Use:   "preview <dir>",
		Short: "Show what a plugin's templates look like, without a cluster",
		Long: `Show what a plugin's templates look like, without a cluster and without klados'
settings: over its own test cases (klados plugin test), over the objects of files
(--object), or over those of a synthetic cluster (--fake-cluster pods=50).

Without --serve it prints what a user would be told, what each action would do and
every expression that failed; with --json also the models. Of tabs that is the first
one: --tab opens another, --dialog a dialog. With --serve it draws
them in the browser with the renderer of the app, in every state, narrow and wide,
dark and light, and again whenever a file changes. No action does anything.

What a file or a case does not give, the plugin's Wasm module computes if it is
built.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if f.serve != "" {
				return servePreview(cmd, args[0], f)
			}
			back, err := author.Apart()
			if err != nil {
				return err
			}
			defer back()
			ctx := quiet(cmd, f.logs)
			v, _, err := loadPreview(ctx, args[0], f)
			if err != nil {
				return unreadable{err}
			}
			defer v.Close()
			return printPreview(ctx, cmd.OutOrStdout(), v, f)
		},
	}
	cmd.Flags().StringVar(&f.serve, "serve", "", "draw it in the browser, on this address of this computer")
	cmd.Flags().Lookup("serve").NoOptDefVal = "127.0.0.1:5181"
	cmd.Flags().StringSliceVar(&f.templates, "template", nil, "only this template, as detailTab/pod (several with commas)")
	cmd.Flags().StringVar(&f.view, "for", "", `only this case or object, as "case running" or "Pod default/web"`)
	cmd.Flags().StringVar(&f.tab, "tab", "", "with this tab open, by its id")
	cmd.Flags().StringVar(&f.dialog, "dialog", "", "this dialog of the templates that have it, by its id")
	cmd.Flags().StringSliceVar(&f.objects, "object", nil, "files with the objects of the cluster, YAML or JSON")
	cmd.Flags().StringToStringVar(&f.data, "data", nil, "the result of a data source: name=file")
	cmd.Flags().StringVar(&f.settings, "settings", "", "a file with the plugin's settings")
	cmd.Flags().BoolVar(&f.readOnly, "read-only", false, "as on a read-only cluster")
	cmd.Flags().StringVar(&f.state, "state", "", "as in this state: "+strings.Join(author.States, ", "))
	cmd.Flags().BoolVar(&f.noWasm, "no-wasm", false, "do not run the plugin's module")
	cmd.Flags().BoolVar(&f.logs, "logs", false, "print what the plugin's module logs")
	cmd.Flags().BoolVar(&f.asJSON, "json", false, "print the models as JSON")
	return cmd
}

// loadPreview reads the plugin and what the flags name. The report says why a
// template is not there.
func loadPreview(ctx context.Context, dir string, f previewFlags) (*author.Preview, *plugin.Report, error) {
	report, err := plugin.Check(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	p, err := author.Open(dir)
	if err != nil {
		return nil, report, err
	}
	opts, err := previewOptions(ctx, p, f)
	if err != nil {
		p.Close()
		return nil, report, err
	}
	return author.NewPreview(p, opts), report, nil
}

func previewOptions(ctx context.Context, p *author.Plugin, f previewFlags) (author.PreviewOptions, error) {
	opts := author.PreviewOptions{ReadOnly: f.readOnly, Now: time.Now()}
	if e := p.Manifest.Extensions; e != nil && e.Enrichers != nil && !f.noWasm {
		_, err := os.Stat(filepath.Join(p.Dir, e.Enrichers.Wasm))
		opts.Wasm = err == nil
	}
	for _, file := range f.objects {
		src, err := os.ReadFile(file)
		if err != nil {
			return opts, err
		}
		objects, err := author.Objects(src)
		if err != nil {
			return opts, fmt.Errorf("%s: %w", file, err)
		}
		opts.Objects = append(opts.Objects, objects...)
	}
	if fakeClusterSpec != "" {
		objects, err := author.FakeObjects(ctx, fakeClusterSpec)
		if err != nil {
			return opts, err
		}
		opts.Objects = append(opts.Objects, objects...)
	}
	for name, file := range f.data {
		value, err := readValue[any](file)
		if err != nil {
			return opts, err
		}
		if opts.Data == nil {
			opts.Data = map[string]any{}
		}
		opts.Data[name] = value
	}
	if f.settings != "" {
		settings, err := readValue[map[string]any](f.settings)
		if err != nil {
			return opts, err
		}
		opts.Settings = settings
	}
	return opts, nil
}

func readValue[T any](file string) (v T, err error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return v, err
	}
	if err := k8syaml.Unmarshal(src, &v); err != nil {
		return v, fmt.Errorf("%s: %w", file, err)
	}
	return v, nil
}

func printPreview(ctx context.Context, out io.Writer, v *author.Preview, f previewFlags) error {
	templates, err := v.Templates()
	if err != nil {
		return unreadable{err}
	}
	prints := []*author.Print{}
	var lacks *author.LacksError
	for _, t := range templates {
		if len(f.templates) > 0 && !slices.Contains(f.templates, t.Template) {
			continue
		}
		for _, subject := range t.Subjects {
			if f.view != "" && f.view != subject {
				continue
			}
			look := author.Look{Template: t.Template, Subject: subject, State: f.state, Tab: f.tab, Dialog: f.dialog}
			err := v.With(ctx, look, func(p *author.Panel) error {
				print, err := p.Print(ctx, look)
				prints = append(prints, print)
				return err
			})
			// Some other template may have the tab or the dialog.
			if errors.As(err, &lacks) {
				continue
			}
			if err != nil {
				return fmt.Errorf("%s for %s: %w", t.Template, subject, err)
			}
		}
	}
	if len(prints) == 0 && lacks != nil {
		return unreadable{lacks}
	}
	if len(prints) == 0 {
		return unreadable{errors.New("there is nothing to show: name a template that loaded (klados plugin check), and give objects of its kind with --object or --fake-cluster, or write a case (klados plugin test --help)")}
	}
	if f.asJSON {
		return printJSON(out, prints, true)
	}
	w := plain{out}
	for i, p := range prints {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "── %s, %s\n%s", p.Template, p.Subject, p.Outline)
		for _, a := range p.Actions {
			printAction(w, a)
		}
		for _, d := range author.Causes(p.Failed) {
			fmt.Fprintf(w, "failed: %s:%d:%d: %s: %s\n", d.File, d.Line, d.Column, d.Expr, d.Message)
		}
	}
	return nil
}

// doing are the kinds of actions that are no verbs.
var doing = map[string]string{"dialog": "open a dialog", "external": "open an address", "openPanel": "open a panel for", "command": "run a command for", "saveSettings": "save the settings"}

// printAction says in a line what an action would do.
func printAction(w io.Writer, a author.Action) {
	fmt.Fprintf(w, "%q would %s", a.Label, cmp.Or(doing[a.Kind], a.Kind))
	if a.Target != nil {
		fmt.Fprintf(w, " %s %s", a.Target.Kind, strings.TrimPrefix(a.Target.Namespace+"/"+a.Target.Name, "/"))
	}
	if len(a.Effect) > 0 {
		fmt.Fprint(w, ": ")
		_ = printJSON(w, a.Effect, false)
	} else {
		fmt.Fprintln(w)
	}
	if a.Disabled != "" {
		fmt.Fprintf(w, "    but it is disabled: %s\n", a.Disabled)
	}
	if a.Error != "" {
		fmt.Fprintf(w, "    but: %s\n", a.Error)
	}
}

func servePreview(cmd *cobra.Command, dir string, f previewFlags) error {
	page, err := fs.Sub(orNoFiles(webAssets), "preview")
	if err != nil {
		return err
	}
	back, err := author.Apart()
	if err != nil {
		return err
	}
	defer back()
	ctx := quiet(cmd, f.logs)
	var srv *author.Server
	web := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	defer func() {
		_ = web.Close()
		if srv != nil {
			srv.Close()
		}
	}()
	failed := make(chan error, 1)
	if err := onEveryChange(ctx, dir, func() error {
		if srv != nil {
			srv.Reload()
			return nil
		}
		s, err := author.NewServer(page, func() (*author.Preview, *plugin.Report, error) { return loadPreview(ctx, dir, f) })
		if err != nil {
			return err
		}
		srv = s
		listener, err := author.Listen(ctx, f.serve)
		if err != nil {
			return unreadable{err}
		}
		web.Handler = srv.Handler(listener.Addr())
		go func() { failed <- web.Serve(listener) }()
		fmt.Fprintf(cmd.OutOrStdout(), "http://%s/  (Ctrl+C ends it)\n", listener.Addr())
		return nil
	}); err != nil {
		return err
	}
	select {
	case err := <-failed:
		return err
	default:
		return nil
	}
}

func orNoFiles(files fs.FS) fs.FS {
	if files == nil {
		return noFiles{}
	}
	return files
}

type noFiles struct{}

func (noFiles) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}
