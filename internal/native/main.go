// Command klados-native is the native desktop client of klados, a preview:
// read-only unless started with --allow-writes, and made to run beside the desktop app (internal/ui/boot says
// what they share). docs/NATIVE_PORT_PLAN.md is the plan.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Vilsol/slox"
	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/fakecluster"
	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/native/app"
	"github.com/Vilsol/klados/internal/ui/boot"
)

func main() {
	fake := flag.String("fake-cluster", "", fakecluster.Usage)
	state := flag.String("fake-cluster-state", "", fakecluster.StateUsage)
	writes := flag.Bool("allow-writes", false, "let changes through to clusters that are not read-only in the settings; without it the client changes nothing")
	plugins := flag.Bool("plugins", false, "load the installed plugins, also while the desktop app of this version or a newer one has them open; not beside an older one, which does not know that it shares what they store")
	flag.Parse()
	// As in klados' own main.
	deadlock.Opts.Disable = os.Getenv("KLADOS_DEADLOCK_DETECT") != "1"
	if err := run(*fake, *state, boot.Options{AllowWrites: *writes, Plugins: *plugins}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(fake, state string, opt boot.Options) (err error) {
	ctx, stop := signal.NotifyContext(logging.Setup(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slox.Debug(ctx, "startup", "at", "main")
	title := app.Title(opt.AllowWrites)
	if fake != "" {
		// Before boot.Start: it moves the config and state directories.
		stopFake, err := fakecluster.Start(ctx, fake, state)
		if err != nil {
			return err
		}
		defer stopFake()
		title += " - FAKE CLUSTER (synthetic objects)"
	}
	ctx, logFile := logging.ToFile(ctx, "klados-native")
	defer func() { logFile.Close(err) }()
	// Not ctx: a signal closes the window, and only then do the services stop.
	svc, err := boot.Start(context.WithoutCancel(ctx), opt)
	if err != nil {
		return err
	}
	defer svc.Close()
	svc.LogFile = logFile.Path()
	slox.Debug(ctx, "startup", "at", "services")
	app.Run(ctx, svc, title)
	return nil
}
