package cmd

import (
	"embed"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Vilsol/slox"
	"github.com/spf13/cobra"

	"github.com/Vilsol/klados/internal/fakecluster"
	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/services"
)

func newServeCmd(assets embed.FS) *cobra.Command {
	var (
		addr           string
		allowedOrigins []string
		allowedHosts   []string
		noAssets       bool
		tlsCert        string
		tlsKey         string
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run klados as a headless web server (Kubernetes/remote hosting)",
		Long:  "Run klados as a headless web server (Kubernetes/remote hosting).\n\n--fake-cluster: " + fakecluster.Usage + ".",
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, host := range allowedHosts {
				if host == "" || strings.ContainsAny(host, "/:*") {
					return fmt.Errorf("--allowed-host %q is no name of a host: it is one such as klados.example.com, without scheme and port", host)
				}
			}
			ctx := logging.Setup()
			if fakeClusterSpec != "" {
				stop, err := fakecluster.Start(ctx, fakeClusterSpec, fakeClusterState)
				if err != nil {
					return err
				}
				defer stop()
			}

			cfg, sess, release, err := services.LoadState(ctx)
			if err != nil {
				return err
			}
			defer release()

			caps := server.Capabilities{
				// Port-forwarding binds the *server's* loopback — useless
				// from a remote browser, so it's off.
				PortForwarding: false,
				OSWindows:      false,
				NativeDialogs:  false,
				Mode:           "server",
			}
			hub := server.NewHub(ctx)
			deps, err := server.Bootstrap(ctx, hub, cfg, sess, caps)
			if err != nil {
				return err
			}
			defer deps.Shutdown()

			var staticAssets fs.FS
			if !noAssets {
				sub, subErr := fs.Sub(assets, "frontend/dist")
				if subErr != nil {
					return fmt.Errorf("embedded frontend assets missing: %w", subErr)
				}
				staticAssets = sub
			}

			srv := server.New(ctx, hub, deps, server.Options{
				Addr:           addr,
				Assets:         staticAssets,
				AllowedOrigins: allowedOrigins,
				AllowedHosts:   allowedHosts,
				KnownHostsOnly: onLoopback(addr),
				TLSCertFile:    tlsCert,
				TLSKeyFile:     tlsKey,
				Capabilities:   caps,
			})
			if err := srv.Start(ctx); err != nil {
				return err
			}
			slox.Info(ctx, "klados server ready", "addr", addr)

			sigCh := make(chan os.Signal, 1)
			signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
			<-sigCh
			slox.Info(ctx, "shutting down")
			return srv.Stop()
		},
	}

	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8080", "address to listen on; klados has no login, so whoever reaches it can use your clusters (':8080' is every network of this computer)")
	cmd.Flags().StringSliceVar(&allowedOrigins, "allowed-origin", nil, "additional CORS/WebSocket origins (e.g. the Vite dev server), and with --addr on loopback the address of a proxy in front; '*' allows all")
	cmd.Flags().StringSliceVar(&allowedHosts, "allowed-host", nil, "host names to answer to, besides localhost, IP addresses and the hosts of --allowed-origin; all others are refused, so that no web site can point a name of its own here (which --addr on loopback refuses by itself). 'localhost' for those alone")
	cmd.Flags().BoolVar(&noAssets, "no-assets", false, "do not serve the embedded frontend (API only; use with an external frontend)")
	cmd.Flags().StringVar(&tlsCert, "tls-cert", "", "TLS certificate file; enables HTTPS and browser HTTP/2 (pair with --tls-key)")
	cmd.Flags().StringVar(&tlsKey, "tls-key", "", "TLS private key file")
	return cmd
}

func onLoopback(addr string) bool {
	a, err := net.ResolveTCPAddr("tcp", addr)
	return err == nil && a.IP.IsLoopback()
}
