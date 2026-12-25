package cmd

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/fakecluster"
)

// runDesktop is provided by desktop.go (default build) and desktop_stub.go
// (-tags headless), so server images build without CGO/GTK/Wails.
var runDesktop func(assets embed.FS) error

// fakeClusterSpec and fakeClusterState are --fake-cluster and
// --fake-cluster-state (internal/fakecluster).
var fakeClusterSpec, fakeClusterState string

func Execute(assets embed.FS) {
	os.Exit(status(newRoot(assets).Execute()))
}

// status says on stderr what the commands did not, and gives the exit status.
func status(err error) int {
	if err == nil {
		return 0
	}
	if _, printed := errors.AsType[exitCode](err); !printed {
		fmt.Fprintln(os.Stderr, err)
	}
	return exitStatus(err)
}

func newRoot(assets embed.FS) *cobra.Command {
	root := &cobra.Command{
		Use:           "klados",
		Short:         "Kubernetes IDE — desktop shell or self-hosted web server",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runDesktop == nil {
				return fmt.Errorf("this build is headless; use `klados serve`")
			}
			return runDesktop(assets)
		},
	}

	root.PersistentFlags().StringVar(&fakeClusterSpec, "fake-cluster", "", fakecluster.Brief)
	root.PersistentFlags().StringVar(&fakeClusterState, "fake-cluster-state", "", fakecluster.StateUsage)
	webAssets, _ = fs.Sub(assets, "frontend/dist")
	root.AddCommand(pluginCmd)
	root.AddCommand(newServeCmd(assets))

	return root
}
