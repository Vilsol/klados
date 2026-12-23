package plugin

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/adrg/xdg"
	experimentalsys "github.com/tetratelabs/wazero/experimental/sys"
	"github.com/tetratelabs/wazero/experimental/sysfs"
	wazerosys "github.com/tetratelabs/wazero/sys"
)

// DataDir is the directory a plugin granted wasi.filesystem sees at /data.
// It is outside the plugins directory, so it holds neither the plugin's
// code nor its manifest, and nothing the plugin writes there is watched.
func DataDir(pluginName string) string {
	return filepath.Join(xdg.DataHome, "klados", "plugin-data", pluginName)
}

// dataFS is wazero's DirFS without links: the guest cannot create symlinks
// or hard links, and no path that passes through a symlink is followed, so
// nothing outside dir is reachable. (DirFS alone follows a relative
// symlink the guest made to any host file: audit C3.)
type dataFS struct {
	experimentalsys.FS
	dir string
}

// dataMount is what the guest gets at /data; readOnly in a klados that does not
// own the plugin.
func dataMount(dir string, readOnly bool) experimentalsys.FS {
	if readOnly {
		return &sysfs.ReadFS{FS: newDataFS(dir)}
	}
	return newDataFS(dir)
}

func newDataFS(dir string) experimentalsys.FS {
	return &dataFS{FS: sysfs.DirFS(dir), dir: dir}
}

// check refuses p when any existing component of it is a symlink; the last
// component is checked only when follow is set.
func (d *dataFS) check(p string, follow bool) experimentalsys.Errno {
	p = path.Clean(strings.TrimSuffix(p, "/"))
	if p == "." || p == "/" || p == "" {
		return 0
	}
	if !fs.ValidPath(p) {
		return experimentalsys.EPERM
	}
	parts := strings.Split(p, "/")
	if !follow {
		parts = parts[:len(parts)-1]
	}
	cur := d.dir
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return 0
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return experimentalsys.ELOOP
		}
	}
	return 0
}

func (d *dataFS) OpenFile(p string, flag experimentalsys.Oflag, perm fs.FileMode) (experimentalsys.File, experimentalsys.Errno) {
	if errno := d.check(p, true); errno != 0 {
		return nil, errno
	}
	return d.FS.OpenFile(p, flag, perm)
}

func (d *dataFS) Lstat(p string) (wazerosys.Stat_t, experimentalsys.Errno) {
	if errno := d.check(p, false); errno != 0 {
		return wazerosys.Stat_t{}, errno
	}
	return d.FS.Lstat(p)
}

func (d *dataFS) Stat(p string) (wazerosys.Stat_t, experimentalsys.Errno) {
	if errno := d.check(p, true); errno != 0 {
		return wazerosys.Stat_t{}, errno
	}
	return d.FS.Stat(p)
}

func (d *dataFS) Mkdir(p string, perm fs.FileMode) experimentalsys.Errno {
	if errno := d.check(p, true); errno != 0 {
		return errno
	}
	return d.FS.Mkdir(p, perm)
}

func (d *dataFS) Chmod(p string, perm fs.FileMode) experimentalsys.Errno {
	if errno := d.check(p, true); errno != 0 {
		return errno
	}
	return d.FS.Chmod(p, perm)
}

func (d *dataFS) Rename(from, to string) experimentalsys.Errno {
	if errno := d.check(from, false); errno != 0 {
		return errno
	}
	if errno := d.check(to, false); errno != 0 {
		return errno
	}
	return d.FS.Rename(from, to)
}

func (d *dataFS) Rmdir(p string) experimentalsys.Errno {
	if errno := d.check(p, false); errno != 0 {
		return errno
	}
	return d.FS.Rmdir(p)
}

func (d *dataFS) Unlink(p string) experimentalsys.Errno {
	if errno := d.check(p, false); errno != 0 {
		return errno
	}
	return d.FS.Unlink(p)
}

func (d *dataFS) Readlink(p string) (string, experimentalsys.Errno) {
	if errno := d.check(p, false); errno != 0 {
		return "", errno
	}
	return d.FS.Readlink(p)
}

func (d *dataFS) Utimens(p string, atim, mtim int64) experimentalsys.Errno {
	if errno := d.check(p, true); errno != 0 {
		return errno
	}
	return d.FS.Utimens(p, atim, mtim)
}

func (d *dataFS) Link(string, string) experimentalsys.Errno { return experimentalsys.EPERM }

func (d *dataFS) Symlink(string, string) experimentalsys.Errno { return experimentalsys.EPERM }
