package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/adrg/xdg"
	"github.com/gofrs/flock"
)

// Owner is the right to change what a plugin keeps: its storage, which is saved
// whole, and its data directory. Several klados may run one plugin from one
// folder (the desktop app, the native client, a server); one of them has it, and
// the others read (NewSecondStorage, PermissionSet.Second). It is a lock on a
// file, so the system lets go of it with the process.
type Owner struct{ file *flock.Flock }

// ErrNotOwner refuses a change in a klados that does not have the plugin.
var ErrNotOwner = errors.New("another klados on this computer has this plugin open, and only that one changes what the plugin stored")

// ownerFile is outside the plugin's folder, which an upgrade replaces. It is
// never removed: whoever holds a removed one would not see who holds the next.
func ownerFile(pluginName string) *flock.Flock {
	return flock.New(filepath.Join(xdg.DataHome, "klados", "plugin-owners", pluginName+".lock"), flock.SetPermissions(0o600))
}

// Own makes this klados the owner, or says that another one is (ErrNotOwner).
// Any other error is of a system that cannot tell.
func Own(pluginName string) (*Owner, error) {
	file := ownerFile(pluginName)
	if err := os.MkdirAll(filepath.Dir(file.Path()), 0o700); err != nil {
		return nil, err
	}
	ok, err := file.TryLock()
	if err == nil && !ok {
		err = ErrNotOwner
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &Owner{file}, nil
}

// Release lets the next klados have it.
func (o *Owner) Release() {
	if o != nil {
		_ = o.file.Close()
	}
}

// AwaitOwnerless waits until no klados owns the plugin, and is false when ctx
// ended first.
func AwaitOwnerless(ctx context.Context, pluginName string, every time.Duration) bool {
	file := ownerFile(pluginName)
	defer func() { _ = file.Close() }()
	free, _ := file.TryRLockContext(ctx, every)
	return free
}
