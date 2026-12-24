package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// exitCode ends the process with a status of its own, after the command printed
// what there is to say.
type exitCode int

func (c exitCode) Error() string { return fmt.Sprintf("exit status %d", int(c)) }

const (
	// exitProblems: the plugin was read, and something is wrong with it.
	exitProblems = exitCode(1)
	// exitUnreadable: there was nothing to check.
	exitUnreadable = 2
)

// unreadable is an error of a command that could not begin.
type unreadable struct{ error }

func (e unreadable) Unwrap() error { return e.error }

func exitStatus(err error) int {
	if c, ok := errors.AsType[exitCode](err); ok {
		return int(c)
	}
	if _, ok := errors.AsType[unreadable](err); ok {
		return exitUnreadable
	}
	return 1
}

func init() { pluginCmd.AddCommand(newPluginCheckCmd()) }

func newPluginCheckCmd() *cobra.Command {
	var asJSON, watch, strict bool
	cmd := &cobra.Command{
		Use:   "check <dir>",
		Short: "Say all that klados would say about a plugin, without running it",
		Long: `Say all that klados would say about a plugin, without running it: its manifest,
its templates, its Wasm module, what it asks for and does not use, what it does
and does not ask for, and what the user is asked at the install.

The exit status is 0 when the plugin is in order (warnings do not count without
--strict), 1 when it is not, and 2 when there is no plugin to check.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			run := func() error {
				r, err := plugin.Check(cmd.Context(), args[0])
				if err != nil {
					return unreadable{err}
				}
				if asJSON {
					err = printJSON(cmd.OutOrStdout(), r, !watch)
				} else {
					printReport(plain{cmd.OutOrStdout()}, args[0], r)
				}
				if err == nil && (r.Count(ui.SeverityError) > 0 || strict && len(r.Problems) > 0) {
					err = exitProblems
				}
				return err
			}
			if !watch {
				return run()
			}
			return onEveryChange(cmd.Context(), args[0], func() error {
				if err := run(); err != nil && !errors.Is(err, exitProblems) {
					fmt.Fprintln(cmd.ErrOrStderr(), err)
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the report as JSON; with --watch one line for each time")
	cmd.Flags().BoolVar(&watch, "watch", false, "check again whenever a file of the plugin changes, until interrupted")
	cmd.Flags().BoolVar(&strict, "strict", false, "a warning is a problem, too")
	return cmd
}

// onEveryChange runs fn now and after each change in dir, also one that comes
// while fn runs, until fn fails, ctx is over or the user interrupts it.
func onEveryChange(ctx context.Context, dir string, fn func() error) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	changed := make(chan struct{}, 1)
	w, err := watchPlugin(ctx, dir, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return err
	}
	defer w.Stop()
	for {
		if err := fn(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
}

func watchPlugin(ctx context.Context, dir string, changed func()) (*plugin.PluginWatcher, error) {
	w, err := plugin.NewPluginWatcher(ctx, func(string) { changed() })
	if err != nil {
		return nil, err
	}
	w.Start()
	if err := w.Watch(dir, filepath.Clean(dir)); err != nil {
		w.Stop()
		return nil, unreadable{fmt.Errorf("watching %s: %w", dir, err)}
	}
	return w, nil
}

func printJSON(w io.Writer, v any, indent bool) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}

// plain keeps what a plugin's text would do to a terminal out of it.
type plain struct{ io.Writer }

func (p plain) Write(b []byte) (int, error) {
	_, err := io.WriteString(p.Writer, plugin.Printable(string(b)))
	return len(b), err
}

func printReport(w io.Writer, dir string, r *plugin.Report) {
	for _, p := range r.Problems {
		// As the shell can open it.
		p.File = filepath.Join(dir, p.File)
		fmt.Fprintln(w, p)
	}
	if len(r.Problems) > 0 {
		fmt.Fprintln(w)
	}
	loaded := 0
	for _, f := range r.Templates {
		if f.Loaded {
			loaded++
		}
	}
	name := r.Name
	if name == "" {
		name = filepath.Base(dir)
	}
	fmt.Fprintf(w, "%s %s: %s, %s\n", name, r.Version, count(r.Count(ui.SeverityError), "problem"), count(r.Count(ui.SeverityWarning), "warning"))
	if len(r.Templates) > 0 {
		fmt.Fprintf(w, "%d of %s would load: %s of %s, %s of %d\n", loaded, count(len(r.Templates), "template"),
			size(r.Cost.TemplateBytes), size(ui.MaxPluginBytes), count(r.Cost.Expressions, "expression"), ui.MaxPluginCompiles)
	}
	if m := r.Cost.Wasm; m != nil {
		fmt.Fprintf(w, "%s: %s of %s, %s, the largest of %s\n", m.File, size(int64(m.Bytes)), size(plugin.MaxWasm), count(m.Functions, "function"), size(int64(m.LargestFunction)))
	}
	if r.Name == "" || r.Count(ui.SeverityError) > 0 && len(r.Asks) == 0 {
		return
	}
	fmt.Fprint(w, "\nAt the install the user is asked to agree to this:\n")
	printGrants(w, r.Asks, false)
	if r.JavaScript > 0 {
		fmt.Fprintf(w, "and to trust the JavaScript of %s of it with the whole of klados.\n", count(r.JavaScript, "part"))
	}
}

func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return count(int(n), "byte")
}
