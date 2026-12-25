package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/services"
)

func init() {
	var opts plugin.RemoteOpts
	var allow []string

	installCmd := &cobra.Command{
		Use:   "install <path-or-oci://ref>",
		Short: "Install a plugin from a local path or OCI registry",
		Long: `Install a plugin from a local path or OCI registry.

klados says what the plugin may do and asks before it installs one, and before an
upgrade that asks for more than you agreed to. A script agrees with --allow, which
names every permission that the plugin asks for:

  klados plugin install ./cm.oci.tar.gz --allow core.v1.pods:list,core.v1.pods:watch,storage

The name javascript trusts the plugin's own JavaScript, if it has any, with the
whole of klados.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A plugin for the klados with a synthetic cluster is not to go into the user's own.
			if fakeClusterState != "" {
				if err := fakecluster.Home(fakeClusterState); err != nil {
					return err
				}
			} else if fakeClusterSpec != "" {
				return errors.New("--fake-cluster keeps nothing: name the folder of its state with --fake-cluster-state, here and when klados starts")
			}
			cfg, err := config.LoadDetached()
			if err != nil {
				return err
			}
			svc, err := services.NewPluginInstaller(cmd.Context(), cfg)
			if err != nil {
				return err
			}
			defer func() { _ = svc.Shutdown() }()
			answer, err := svc.InstallPluginWith(args[0], opts)
			switch {
			case errors.Is(err, plugin.ErrAuthRequired):
				return errors.New("authentication required — use --username/--password or --token")
			case err != nil:
				return err
			}
			var allowed []string
			if cmd.Flags().Changed("allow") {
				allowed = append([]string{}, allow...)
			}
			in := bufio.NewReader(cmd.InOrStdin())
			for answer.Question != nil {
				q := answer.Question
				printQuestion(cmd.OutOrStdout(), q)
				components, err := agree(cmd.OutOrStdout(), in, q, allowed)
				if err != nil {
					return err
				}
				if answer, err = svc.AgreeToPlugin(q.ID, components); err != nil {
					return err
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "installed %s %s\n", answer.Installed.Name, answer.Installed.Version)
			return nil
		},
	}

	installCmd.Flags().StringVarP(&opts.Username, "username", "u", "", "registry username")
	installCmd.Flags().StringVarP(&opts.Password, "password", "p", "", "registry password")
	installCmd.Flags().StringVarP(&opts.Token, "token", "t", "", "registry bearer token")
	installCmd.Flags().BoolVar(&opts.Insecure, "insecure", false, "use plain HTTP")
	installCmd.Flags().StringSliceVar(&allow, "allow", nil, "agree to these permissions without being asked; all that the plugin asks for must be named")
	pluginCmd.AddCommand(installCmd)
}

func printQuestion(w io.Writer, q *services.PluginQuestion) {
	fmt.Fprintf(w, "%s %s (it calls itself %q)\n", q.Name, q.Version, q.DisplayName)
	if q.Source != "" {
		fmt.Fprintf(w, "from %s\n", q.Source)
	}
	for _, r := range q.Reasons {
		fmt.Fprintf(w, "* %s\n", r)
	}
	printGrants(w, q.Grants, q.From != "")
}

// printGrants says what a plugin asks for; upgrade marks what is new.
func printGrants(w io.Writer, grants []plugin.Grant, upgrade bool) {
	if len(grants) == 0 {
		fmt.Fprintln(w, "It asks for no permissions.")
		return
	}
	fmt.Fprintf(w, "\n%s\n", plugin.GrantScope)
	for _, g := range grants {
		mark := " "
		if g.Level == plugin.LevelDanger {
			mark = "!"
		}
		fmt.Fprintf(w, "%s %s", mark, g.Text)
		if g.New && upgrade {
			fmt.Fprint(w, " [new]")
		}
		fmt.Fprintf(w, "  (%s)\n", strings.Join(g.Keys, ", "))
		for _, use := range g.Uses {
			fmt.Fprintf(w, "    %s\n", use)
		}
		if len(g.Unused) > 0 {
			fmt.Fprintf(w, "    nothing in the plugin uses %s\n", strings.Join(g.Unused, ", "))
		}
	}
	fmt.Fprintln(w)
}

// agree gets the user's yes, from allowed when that is not nil, and tells
// whether it is also one to the plugin's JavaScript.
func agree(w io.Writer, in *bufio.Reader, q *services.PluginQuestion, allowed []string) (components bool, err error) {
	var asked []string
	for _, g := range q.Grants {
		asked = append(asked, g.Keys...)
	}
	yes := func(question string) (bool, error) {
		fmt.Fprintf(w, "%s [y/N] ", question)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(w)
			return false, fmt.Errorf("nothing was installed: nobody answered. To agree in a script, name what it asks for: --allow %q", strings.Join(asked, ","))
		}
		line = strings.ToLower(strings.TrimSpace(line))
		return line == "y" || line == "yes", nil
	}
	if allowed != nil {
		missing := slices.DeleteFunc(asked, func(key string) bool { return slices.Contains(allowed, key) })
		if len(missing) > 0 {
			return false, fmt.Errorf("nothing was installed: --allow does not name %s", strings.Join(missing, ", "))
		}
		components = slices.Contains(allowed, plugin.KeyJavaScript)
	} else {
		ok, err := yes("Agree and install it?")
		if err != nil {
			return false, err
		}
		if !ok {
			return false, errors.New("nothing was installed")
		}
	}
	if q.Components == nil {
		return false, nil
	}
	fmt.Fprintln(w, q.Components.Text)
	if allowed == nil {
		if components, err = yes("Trust its JavaScript with the whole of klados?"); err != nil {
			return false, err
		}
	}
	if !components {
		fmt.Fprintln(w, "Its JavaScript stays off. You can trust it later on the plugins page.")
	}
	return components, nil
}
