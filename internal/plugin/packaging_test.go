package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestPackUnpack_RoundTrip(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "manifest.json", `{
		"schemaVersion": 1,
		"name": "test-plugin",
		"version": "0.2.0",
		"displayName": "Test Plugin",
		"minHostVersion": "0.1.0"
	}`)
	writeFile(t, src, "ui/index.js", `export default {}`)
	writeFile(t, src, "descriptors/pods.yaml", `gvr: "core.v1.pods"`)
	writeFile(t, src, "assets/logo.svg", `<svg/>`)
	writeFile(t, src, "strings/en.json", `{}`)
	writeFile(t, src, "testdata/ui/a.yaml", `a: b`)

	archivePath, err := Pack(src, true)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasSuffix(archivePath, ".oci.tar.gz"))

	dest := t.TempDir()
	err = Unpack(archivePath, dest)
	testza.AssertNoError(t, err)

	pluginDir := filepath.Join(dest, "test-plugin")
	assertFileExists(t, pluginDir, "manifest.json")
	assertFileExists(t, pluginDir, "ui/index.js")
	assertFileExists(t, pluginDir, "descriptors/pods.yaml")
	assertFileExists(t, pluginDir, "assets/logo.svg")
	assertFileExists(t, pluginDir, "strings/en.json")
	_, err = os.Stat(filepath.Join(pluginDir, "testdata"))
	testza.AssertTrue(t, os.IsNotExist(err))

	manifestData, _ := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
	testza.AssertContains(t, string(manifestData), "test-plugin")
}

// A plugin's folder may be a stranger's, and what is packed gets published.
func TestPack_StaysInTheFolder(t *testing.T) {
	const manifest = `{"schemaVersion":1,"name":"%s","version":"1.0.0","displayName":"P","minHostVersion":"0.1.0","extensions":{"enrichers":{"wasm":"%s","gvrs":["core.v1.pods"]}}}`
	outside := t.TempDir()
	writeFile(t, outside, "token", "s3cret")
	secret := filepath.Join(outside, "token")
	for name, make := range map[string]func(dir string){
		"file": func(dir string) { testza.AssertNoError(t, os.Symlink(secret, filepath.Join(dir, "assets/logo.svg"))) },
		"manifest": func(dir string) {
			testza.AssertNoError(t, os.Remove(filepath.Join(dir, "manifest.json")))
			testza.AssertNoError(t, os.Symlink(secret, filepath.Join(dir, "manifest.json")))
		},
		"wasm": func(dir string) {
			rel, _ := filepath.Rel(dir, secret)
			writeFile(t, dir, "manifest.json", fmt.Sprintf(manifest, "p", rel))
		},
		"archive": func(dir string) { testza.AssertNoError(t, os.Symlink(secret, filepath.Join(dir, "p-1.0.0.oci.tar"))) },
		"name": func(dir string) {
			rel, _ := filepath.Rel(dir, outside)
			writeFile(t, dir, "manifest.json", fmt.Sprintf(manifest, rel+"/token", "p.wasm"))
		},
	} {
		dir := t.TempDir()
		writeFile(t, dir, "manifest.json", fmt.Sprintf(manifest, "p", "p.wasm"))
		writeFile(t, dir, "p.wasm", "wasm")
		writeFile(t, dir, "assets/a.svg", "<svg/>")
		make(dir)
		_, err := Pack(dir, false)
		testza.AssertNotNil(t, err, name)
		left, _ := os.ReadDir(outside)
		testza.AssertLen(t, left, 1, name)
		data, _ := os.ReadFile(secret)
		testza.AssertEqual(t, "s3cret", string(data), name)
		testza.AssertNoError(t, os.WriteFile(secret, []byte("s3cret"), 0o600))
	}
}

func TestPack_Uncompressed(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "manifest.json", `{
		"schemaVersion": 1,
		"name": "test-plugin",
		"version": "1.0.0",
		"displayName": "Test Plugin",
		"minHostVersion": "0.1.0"
	}`)

	archivePath, err := Pack(src, false)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasSuffix(archivePath, ".oci.tar"))

	dest := t.TempDir()
	err = Unpack(archivePath, dest)
	testza.AssertNoError(t, err)
	assertFileExists(t, filepath.Join(dest, "test-plugin"), "manifest.json")
}

func TestUnpack_GzipDetection(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "manifest.json", `{
		"schemaVersion": 1,
		"name": "detect-plugin",
		"version": "0.1.0",
		"displayName": "Detect Plugin",
		"minHostVersion": "0.1.0"
	}`)

	// Pack compressed, rename to .oci.tar (wrong extension) — should still work
	archivePath, err := Pack(src, true)
	testza.AssertNoError(t, err)
	renamed := strings.TrimSuffix(archivePath, ".gz")
	err = os.Rename(archivePath, renamed)
	testza.AssertNoError(t, err)

	dest := t.TempDir()
	err = Unpack(renamed, dest)
	testza.AssertNoError(t, err)
	assertFileExists(t, filepath.Join(dest, "detect-plugin"), "manifest.json")
}

func TestPack_WithWasm(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "manifest.json", `{
		"schemaVersion": 1,
		"name": "wasm-plugin",
		"version": "0.1.0",
		"displayName": "Wasm Plugin",
		"minHostVersion": "0.1.0",
		"extensions": {
			"enrichers": {
				"gvrs": ["core.v1.pods"],
				"wasm": "plugin.wasm"
			}
		}
	}`)
	writeFile(t, src, "plugin.wasm", "\x00asm\x01\x00\x00\x00") // fake wasm magic

	archivePath, err := Pack(src, true)
	testza.AssertNoError(t, err)

	dest := t.TempDir()
	err = Unpack(archivePath, dest)
	testza.AssertNoError(t, err)
	assertFileExists(t, filepath.Join(dest, "wasm-plugin"), "plugin.wasm")
}

func TestUnpack_InvalidArchive(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "bad*.tar")
	testza.AssertNoError(t, err)
	f.WriteString("not a tar file")
	f.Close()

	dest := t.TempDir()
	err = Unpack(f.Name(), dest)
	testza.AssertNotNil(t, err)
}

type testLayer struct {
	mediaType string
	title     string
	data      []byte
}

type testTarEntry struct {
	name     string
	typeflag byte
	linkname string
	data     string
}

func testTarGz(t *testing.T, entries []testTarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		typeflag := e.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Typeflag: typeflag, Linkname: e.linkname, Mode: 0o640}
		if typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.data))
		}
		testza.AssertNoError(t, tw.WriteHeader(hdr))
		if typeflag == tar.TypeReg {
			_, err := tw.Write([]byte(e.data))
			testza.AssertNoError(t, err)
		}
	}
	testza.AssertNoError(t, tw.Close())
	testza.AssertNoError(t, gw.Close())
	return buf.Bytes()
}

// buildTestArchive writes a .oci.tar with correct digests; tamper may mutate blobs after the descriptors are computed.
func buildTestArchive(t *testing.T, config string, layers []testLayer, tamper func(blobs map[string][]byte)) string {
	t.Helper()
	blobs := map[string][]byte{}
	configDesc := addBlob(blobs, []byte(config), mediaTypeConfig)
	var descs []ociDescriptor
	for _, l := range layers {
		d := addBlob(blobs, l.data, l.mediaType)
		d.Title = l.title
		descs = append(descs, d)
	}
	manData, err := json.Marshal(ociManifest{SchemaVersion: 2, Config: configDesc, Layers: descs})
	testza.AssertNoError(t, err)
	manDesc := addBlob(blobs, manData, "application/vnd.oci.image.manifest.v1+json")
	indexData, err := json.Marshal(ociIndex{SchemaVersion: 2, Manifests: []ociDescriptor{manDesc}})
	testza.AssertNoError(t, err)
	if tamper != nil {
		tamper(blobs)
	}

	path := filepath.Join(t.TempDir(), "crafted.oci.tar")
	f, err := os.Create(path)
	testza.AssertNoError(t, err)
	defer f.Close()
	tw := tar.NewWriter(f)
	testza.AssertNoError(t, writeTarEntry(tw, "index.json", indexData))
	for digest, data := range blobs {
		testza.AssertNoError(t, writeTarEntry(tw, "blobs/sha256/"+strings.TrimPrefix(digest, "sha256:"), data))
	}
	testza.AssertNoError(t, tw.Close())
	return path
}

func listTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	testza.AssertNoError(t, err)
	return out
}

func TestUnpack_RejectsHostileArchives(t *testing.T) {
	const okConfig = `{"name":"evil-plugin","version":"0.1.0"}`
	wasm := func(title string) []testLayer {
		return []testLayer{{mediaType: mediaTypeWasm, title: title, data: []byte("payload")}}
	}
	ui := func(entries ...testTarEntry) []testLayer {
		return []testLayer{{mediaType: mediaTypeUI, data: testTarGz(t, entries)}}
	}

	tests := []struct {
		name   string
		config string
		layers []testLayer
		tamper func(map[string][]byte)
	}{
		{name: "name parent traversal", config: `{"name":"../../name-escape"}`},
		{name: "name dot-dot", config: `{"name":".."}`},
		{name: "name absolute", config: `{"name":"/tmp/klados-abs-escape"}`},
		{name: "name with separator", config: `{"name":"a/b"}`},
		{name: "name uppercase", config: `{"name":"Evil"}`},
		{name: "wasm title parent traversal", config: okConfig, layers: wasm("../../../layer-escape.txt")},
		{name: "wasm title traversal after clean", config: okConfig, layers: wasm("sub/../../layer-escape.txt")},
		{name: "wasm title absolute", config: okConfig, layers: wasm("/layer-escape.txt")},
		{name: "tar entry parent traversal", config: okConfig, layers: ui(
			testTarEntry{name: "ui/ok.js", data: "ok"},
			testTarEntry{name: "../../tar-escape.txt", data: "x"},
		)},
		{name: "tar entry traversal after clean", config: okConfig, layers: ui(
			testTarEntry{name: "ui/../../../tar-escape.txt", data: "x"},
		)},
		{name: "tar entry absolute", config: okConfig, layers: ui(
			testTarEntry{name: "/tar-escape.txt", data: "x"},
		)},
		{name: "tar symlink then write through it", config: okConfig, layers: ui(
			testTarEntry{name: "ui/link", typeflag: tar.TypeSymlink, linkname: "../../.."},
			testTarEntry{name: "ui/link/tar-escape.txt", data: "x"},
		)},
		{name: "tar hardlink", config: okConfig, layers: ui(
			testTarEntry{name: "ui/hard", typeflag: tar.TypeLink, linkname: "../../../../etc/passwd"},
		)},
		{name: "tampered layer blob", config: okConfig, layers: wasm("plugin.wasm"), tamper: func(blobs map[string][]byte) {
			for d, data := range blobs {
				if string(data) == "payload" {
					blobs[d] = []byte("tampered")
				}
			}
		}},
		{name: "tampered config blob", config: okConfig, tamper: func(blobs map[string][]byte) {
			for d, data := range blobs {
				if string(data) == okConfig {
					blobs[d] = []byte(`{"name":"evil-plugin","version":"9.9.9"}`)
				}
			}
		}},
		{name: "wasm layer shipping host storage", config: okConfig, layers: wasm(storageFile)},
		{name: "tar entry shipping host storage", config: okConfig, layers: ui(
			testTarEntry{name: storageFile, data: `{"seeded":"value"}`},
		)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := buildTestArchive(t, tt.config, tt.layers, tt.tamper)
			base := t.TempDir()
			pluginsDir := filepath.Join(base, "a", "b", "plugins")
			testza.AssertNoError(t, os.MkdirAll(pluginsDir, 0o750))

			testza.AssertNotNil(t, Unpack(archive, pluginsDir))
			testza.AssertEqual(t, []string{".", "a", "a/b", "a/b/plugins"}, listTree(t, base))
		})
	}
}

func TestUnpack_AllowsDotPrefixedNames(t *testing.T) {
	archive := buildTestArchive(t, `{"name":"dots-plugin"}`, []testLayer{{
		mediaType: mediaTypeUI,
		data:      testTarGz(t, []testTarEntry{{name: "..foo.js", data: "ok"}}),
	}}, nil)
	pluginsDir := t.TempDir()
	testza.AssertNoError(t, Unpack(archive, pluginsDir))
	assertFileExists(t, filepath.Join(pluginsDir, "dots-plugin"), "..foo.js")
}

func TestUnpack_ReplacesExistingInstall(t *testing.T) {
	pluginsDir := t.TempDir()
	writeFile(t, pluginsDir, "dots-plugin/stale.txt", "old")
	archive := buildTestArchive(t, `{"name":"dots-plugin"}`, nil, nil)
	testza.AssertNoError(t, Unpack(archive, pluginsDir))
	testza.AssertEqual(t, []string{".", "dots-plugin", "dots-plugin/manifest.json"}, listTree(t, pluginsDir))
}

func TestUnpack_RejectedArchiveKeepsExistingInstall(t *testing.T) {
	pluginsDir := t.TempDir()
	writeFile(t, pluginsDir, "evil-plugin/manifest.json", "old")
	archive := buildTestArchive(t, `{"name":"evil-plugin"}`, []testLayer{{mediaType: mediaTypeWasm, title: "../x", data: []byte("x")}}, nil)
	testza.AssertNotNil(t, Unpack(archive, pluginsDir))
	testza.AssertEqual(t, []string{".", "evil-plugin", "evil-plugin/manifest.json"}, listTree(t, pluginsDir))
	data, _ := os.ReadFile(filepath.Join(pluginsDir, "evil-plugin", "manifest.json"))
	testza.AssertEqual(t, "old", string(data))
}

func TestUnpack_ReinstallKeepsStorage(t *testing.T) {
	pluginsDir := t.TempDir()
	writeFile(t, pluginsDir, "kv-plugin/manifest.json", "old")
	writeFile(t, pluginsDir, "kv-plugin/"+storageFile, `{"k":"v"}`)
	writeFile(t, pluginsDir, "kv-plugin/wasi-data.bin", "plugin-written")
	before, err := os.Lstat(filepath.Join(pluginsDir, "kv-plugin", storageFile))
	testza.AssertNoError(t, err)

	testza.AssertNoError(t, Unpack(buildTestArchive(t, `{"name":"kv-plugin"}`, nil, nil), pluginsDir))

	testza.AssertEqual(t, []string{".", "kv-plugin", "kv-plugin/manifest.json", "kv-plugin/" + storageFile}, listTree(t, pluginsDir))
	after, err := os.Lstat(filepath.Join(pluginsDir, "kv-plugin", storageFile))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, os.SameFile(before, after))
	data, _ := os.ReadFile(filepath.Join(pluginsDir, "kv-plugin", storageFile))
	testza.AssertEqual(t, `{"k":"v"}`, string(data))
}

func TestUnpack_ReinstallDoesNotCarryStorageSymlink(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.json")
	testza.AssertNoError(t, os.WriteFile(outside, []byte("secret"), 0o600))
	pluginsDir := t.TempDir()
	writeFile(t, pluginsDir, "kv-plugin/manifest.json", "old")
	testza.AssertNoError(t, os.Symlink(outside, filepath.Join(pluginsDir, "kv-plugin", storageFile)))

	testza.AssertNoError(t, Unpack(buildTestArchive(t, `{"name":"kv-plugin"}`, nil, nil), pluginsDir))

	testza.AssertEqual(t, []string{".", "kv-plugin", "kv-plugin/manifest.json"}, listTree(t, pluginsDir))
	data, err := os.ReadFile(outside)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "secret", string(data))
}

func TestActivatePlugin_FailureRestoresStorage(t *testing.T) {
	pluginsDir := t.TempDir()
	dest := filepath.Join(pluginsDir, "kv-plugin")
	staging := filepath.Join(pluginsDir, ".install-1")
	writeFile(t, pluginsDir, "kv-plugin/manifest.json", "old")
	writeFile(t, pluginsDir, "kv-plugin/"+storageFile, `{"k":"v"}`)
	writeFile(t, pluginsDir, ".install-1/manifest.json", "new")

	orig := rename
	t.Cleanup(func() { rename = orig })
	rename = func(oldpath, newpath string) error {
		if oldpath == staging && newpath == dest {
			return os.ErrPermission
		}
		return orig(oldpath, newpath)
	}

	testza.AssertNotNil(t, activatePlugin(staging, dest))

	testza.AssertEqual(t, []string{".", ".install-1", ".install-1/manifest.json", "kv-plugin", "kv-plugin/manifest.json", "kv-plugin/" + storageFile}, listTree(t, pluginsDir))
	data, _ := os.ReadFile(filepath.Join(dest, storageFile))
	testza.AssertEqual(t, `{"k":"v"}`, string(data))
	data, _ = os.ReadFile(filepath.Join(dest, "manifest.json"))
	testza.AssertEqual(t, "old", string(data))
}

func TestCopyPluginDir_RejectsInvalidName(t *testing.T) {
	src := t.TempDir()
	writeFile(t, src, "manifest.json", `{"name":"../escape"}`)
	base := t.TempDir()
	pluginsDir := filepath.Join(base, "plugins")
	testza.AssertNoError(t, os.MkdirAll(pluginsDir, 0o750))
	_, err := CopyPluginDir(src, pluginsDir)
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, []string{".", "plugins"}, listTree(t, base))
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func assertFileExists(t *testing.T, dir, rel string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected file %s to exist: %v", path, err)
	}
}

// fullDisk takes nothing.
type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

func TestWriteArchive_AFullDiskIsSaid(t *testing.T) {
	for _, compress := range []bool{false, true} {
		// So little that all of it waits until the end.
		testza.AssertErrorIs(t, writeArchive(fullDisk{}, compress, []byte("{}"), []byte("{}"), nil), syscall.ENOSPC, compress)
	}
}
