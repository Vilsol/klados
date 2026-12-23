package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

func TestUnpack_StopsAtItsLimit(t *testing.T) {
	was := maxUnpacked
	maxUnpacked = 1 << 20
	t.Cleanup(func() { maxUnpacked = was })
	const config = `{"name":"evil-plugin","version":"0.1.0"}`
	zeros := strings.Repeat("\x00", 700<<10)
	layer := func(name string) testLayer {
		return testLayer{mediaType: mediaTypeUI, data: testTarGz(t, []testTarEntry{{name: name, data: zeros}})}
	}
	unpack := func(archive string) error {
		dest := t.TempDir()
		err := Unpack(archive, dest)
		if err != nil {
			testza.AssertEqual(t, []string{"."}, listTree(t, dest))
		}
		return err
	}

	testza.AssertNoError(t, unpack(buildTestArchive(t, config, []testLayer{layer("ui/a")}, nil)))
	testza.AssertErrorIs(t, unpack(buildTestArchive(t, config, []testLayer{layer("ui/a"), layer("ui/b")}, nil)), errUnpacked)

	outer := testTarGz(t, []testTarEntry{{name: "a", data: zeros}, {name: "b", data: zeros}})
	path := filepath.Join(t.TempDir(), "bomb.oci.tar.gz")
	testza.AssertNoError(t, os.WriteFile(path, outer, 0o600))
	testza.AssertErrorIs(t, unpack(path), errUnpacked)
}

func TestPush_WritesNothingOutsideItsFolder(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "tmp")
	testza.AssertNoError(t, os.MkdirAll(tmp, 0o700))
	t.Setenv("TMPDIR", tmp)
	path := filepath.Join(t.TempDir(), "evil.oci.tar.gz")
	testza.AssertNoError(t, os.WriteFile(path, testTarGz(t, []testTarEntry{{name: "../../escaped", data: "x"}}), 0o600))

	testza.AssertNotNil(t, PushToRegistry(path, "oci://127.0.0.1:1/x/y:1", RemoteOpts{Insecure: true}))
	_, err := os.Stat(filepath.Join(filepath.Dir(tmp), "escaped"))
	testza.AssertTrue(t, os.IsNotExist(err))
}

func TestCopyPluginDir_CopiesFilesOnly(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "kubeconfig")
	testza.AssertNoError(t, os.WriteFile(secret, []byte("token"), 0o600))
	for name, create := range map[string]func(path string) error{
		"link": func(path string) error { return os.Symlink(secret, path) },
		"pipe": func(path string) error { return syscall.Mkfifo(path, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			src, plugins := t.TempDir(), t.TempDir()
			writeFile(t, src, "manifest.json", `{"name":"evil-plugin"}`)
			writeFile(t, src, "ui/a", "a")
			testza.AssertNoError(t, create(filepath.Join(src, "ui", "b")))

			done := goDone(func() error { _, err := CopyPluginDir(src, plugins); return err })
			select {
			case err := <-done:
				testza.AssertNotNil(t, err)
			case <-time.After(10 * time.Second):
				t.Fatal("it waits for the pipe")
			}
			data, _ := os.ReadFile(filepath.Join(plugins, "evil-plugin", "ui", "b"))
			testza.AssertEqual(t, "", string(data))
		})
	}
}

func goDone(fn func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	return done
}
