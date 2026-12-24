package plugin

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/adrg/xdg"
	"github.com/gofrs/flock"

	"github.com/Vilsol/klados/internal/statefile"
)

// Owner is the right to change what a plugin keeps: its storage, which is saved
// whole, and its data directory. Several klados may run one plugin from one
// folder (the desktop app, the native client, a server); one of them has it, and
// the others read (NewSecondStorage, PermissionSet.Second).
type Owner = statefile.Owner

// ErrNotOwner refuses a change in a klados that does not have the plugin.
var ErrNotOwner = errors.New("another klados on this computer has this plugin open, and only that one changes what the plugin stored")

// ownerFile is outside the plugin's folder, which an upgrade replaces.
func ownerFile(pluginName string) string {
	return filepath.Join(xdg.DataHome, "klados", "plugin-owners", pluginName+".lock")
}

// Own makes this klados the owner, or says that another one is (ErrNotOwner).
// Any other error is of a system that cannot tell.
func Own(pluginName string) (*Owner, error) {
	owner, err := statefile.Own(ownerFile(pluginName))
	if errors.Is(err, statefile.ErrOwned) {
		err = ErrNotOwner
	}
	return owner, err
}

// AwaitOwnerless waits until no klados owns the plugin, and is false when ctx
// ended first.
func AwaitOwnerless(ctx context.Context, pluginName string, every time.Duration) bool {
	file := flock.New(ownerFile(pluginName), flock.SetPermissions(0o600))
	defer func() { _ = file.Close() }()
	free, _ := file.TryRLockContext(ctx, every)
	return free
}
