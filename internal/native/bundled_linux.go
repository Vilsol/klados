package main

import (
	"os"
	"path/filepath"

	"github.com/ebitengine/purego"
)

// go-gui opens these by name. An AppImage has them in usr/lib/klados-native for
// a system without; the system's own come first, as its GL driver is built
// against them. A path in the environment would reach what klados starts.
func init() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Join(filepath.Dir(exe), "..", "lib", "klados-native")
	if _, err := os.Stat(dir); err != nil {
		return
	}
	for _, name := range []string{"libffi.so.8", "libwayland-client.so.0", "libwayland-egl.so.1", "libxkbcommon.so.0"} {
		if _, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			_, _ = purego.Dlopen(filepath.Join(dir, name), purego.RTLD_NOW|purego.RTLD_GLOBAL)
		}
	}
}
