package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/plugin/author"
)

func init() { pluginCmd.AddCommand(newPluginInitCmd()) }

func newPluginInitCmd() *cobra.Command {
	var n author.NewPlugin
	var wasm, templates bool
	cmd := &cobra.Command{
		Use:   "init <dir>",
		Short: "Write a new plugin that works",
		Long: `Write a new plugin that works: a tab on the page of a pod and a column in the list
of pods, drawn by templates, with test cases, and the schemas for the editor. It
asks for no permission.

--wasm adds a module in Go with a function that a template reads, and tests in Go.
The Go SDK is not published yet, so --sdk names its folder in a checkout of klados
(sdk/go).`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case !templates:
				return unreadable{errors.New("a plugin without templates is not written: see docs/PLUGIN_ARCHITECTURE.md")}
			case wasm && n.SDK == "":
				return unreadable{errors.New("--wasm needs --sdk <klados>/sdk/go: the Go SDK is not published yet")}
			case !wasm:
				n.SDK = ""
			}
			dir := args[0]
			files, err := n.Write(dir)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "wrote %s to %s. Next, there:\n\n", count(len(files), "file"), dir)
			if wasm {
				fmt.Fprintln(w, "  go mod tidy\n  GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o dist/plugin.wasm .\n  go test ./...")
			}
			fmt.Fprintln(w, "  klados plugin check .\n  klados plugin test .\n  klados plugin preview . --serve")
			return nil
		},
	}
	cmd.Flags().StringVar(&n.Name, "name", "", "the plugin's name (default: that of the folder)")
	cmd.Flags().StringVar(&n.DisplayName, "display-name", "", "what users call it")
	cmd.Flags().BoolVar(&templates, "ui", true, "with templates")
	cmd.Flags().BoolVar(&wasm, "wasm", false, "with a Wasm module in Go")
	cmd.Flags().StringVar(&n.SDK, "sdk", "", "the folder of the Go SDK, for --wasm")
	return cmd
}
