package cmd

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Vilsol/slox"
	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/plugin/author"
)

func init() { pluginCmd.AddCommand(newPluginTestCmd()) }

func newPluginTestCmd() *cobra.Command {
	var update, asJSON, logs bool
	var run string
	cmd := &cobra.Command{
		Use:   "test <dir>",
		Short: "Run the test cases beside a plugin",
		Long: `Run the test cases beside a plugin, without a cluster and without klados' settings.

A case is a folder with an inputs.yaml, which says what is read (object: a file, objects:
the others of the cluster, tab: the one that is open, …; docs/plugin-ui/test-cases.md
has all of it), and with what is expected:

  testdata/ui/<slot>/<id>/<case>/     a template: outline.txt (what the user is
                                      told), actions.yaml (what each action would
                                      do) and model.json (all of it)
  testdata/enrichers/<gvr>/<case>/    a function of the Wasm module: result.yaml
  testdata/data/<name>/<case>/
  testdata/commands/<id>/<case>/

--update writes what is expected. Read it: it is what the user will see. Files that
a case does not want compared can be deleted; one has to stay.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			match, err := regexp.Compile(run)
			if err != nil {
				return unreadable{fmt.Errorf("--run: %w", err)}
			}
			p, ctx, done, err := openPlugin(cmd, args[0], logs)
			if err != nil {
				return err
			}
			defer done()
			outcomes, err := p.Test(ctx, match, update)
			if err != nil {
				return unreadable{err}
			}
			if asJSON {
				if outcomes == nil {
					outcomes = []author.Outcome{}
				}
				err = printJSON(cmd.OutOrStdout(), outcomes, true)
			} else {
				printOutcomes(plain{cmd.OutOrStdout()}, args[0], outcomes)
			}
			for _, o := range outcomes {
				if err == nil && !o.OK {
					err = exitProblems
				}
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&update, "update", false, "write what is expected of the cases")
	cmd.Flags().StringVar(&run, "run", "", "run only the cases whose folder matches this regular expression")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the outcomes as JSON")
	cmd.Flags().BoolVar(&logs, "logs", false, "print what the plugin's module logs")
	return cmd
}

// openPlugin loads a plugin for a command that evaluates it, apart from whatever is
// installed.
func openPlugin(cmd *cobra.Command, dir string, logs bool) (p *author.Plugin, ctx context.Context, done func(), err error) {
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		return nil, nil, nil, unreadable{fmt.Errorf("%s is no plugin: %w", dir, err)}
	}
	back, err := author.Apart()
	if err != nil {
		return nil, nil, nil, err
	}
	if p, err = author.Open(dir); err != nil {
		back()
		return nil, nil, nil, unreadable{fmt.Errorf("the plugin does not load; klados plugin check says where: %w", err)}
	}
	return p, quiet(cmd, logs), func() { p.Close(); back() }, nil
}

// quiet is the context for what logs as the app does: only a plugin's own words
// are wanted here, and only when asked for.
func quiet(cmd *cobra.Command, logs bool) context.Context {
	handler := slog.DiscardHandler
	if logs {
		handler = slog.NewTextHandler(plain{cmd.ErrOrStderr()}, &slog.HandlerOptions{Level: slog.LevelDebug})
	}
	return slox.Into(cmd.Context(), slog.New(handler))
}

func printOutcomes(w io.Writer, dir string, outcomes []author.Outcome) {
	bad := 0
	for _, o := range outcomes {
		word := "ok  "
		switch {
		case !o.OK:
			word = "FAIL"
			bad++
		case len(o.Updated) > 0:
			word = "new "
		}
		fmt.Fprintf(w, "%s %s", word, filepath.Join(dir, o.Name))
		if len(o.Updated) > 0 {
			fmt.Fprintf(w, "  (%s)", strings.Join(o.Updated, ", "))
		}
		fmt.Fprintln(w)
		if o.Problem != "" {
			fmt.Fprintln(w, "     "+strings.ReplaceAll(o.Problem, "\n", "\n     "))
		}
		for _, d := range author.Causes(o.Failed) {
			fmt.Fprintf(w, "     an expression failed: %s:%d:%d: %s: %s\n", filepath.Join(dir, d.File), d.Line, d.Column, d.Expr, d.Message)
		}
	}
	switch {
	case len(outcomes) == 0:
		fmt.Fprintln(w, "no test cases; klados plugin test --help says what one is")
	case bad > 0:
		fmt.Fprintf(w, "\n%d of %s failed\n", bad, count(len(outcomes), "case"))
	default:
		fmt.Fprintf(w, "\n%s passed\n", count(len(outcomes), "case"))
	}
}
