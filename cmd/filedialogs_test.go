//go:build !headless

package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestReserveDownload_NeverClobbers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")

	first, err := reserveDownload(dir, "ns-pod-app.log")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, filepath.Join(dir, "ns-pod-app.log"), first)
	testza.AssertNoError(t, os.WriteFile(first, []byte("keep me"), 0o644))

	second, err := reserveDownload(dir, "ns-pod-app.log")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, filepath.Join(dir, "ns-pod-app (1).log"), second)

	third, err := reserveDownload(dir, "ns-pod-app.log")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, filepath.Join(dir, "ns-pod-app (2).log"), third)

	kept, err := os.ReadFile(first)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "keep me", string(kept))
}

func TestReserveDownload_KeepsNameInsideDir(t *testing.T) {
	dir := t.TempDir()
	path, err := reserveDownload(dir, "../../escape.log")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, filepath.Join(dir, "escape.log"), path)
}
