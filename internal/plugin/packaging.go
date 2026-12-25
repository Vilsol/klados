package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	mediaTypeConfig      = "application/vnd.klados.plugin.manifest.v1+json"
	mediaTypeWasm        = "application/vnd.klados.plugin.wasm.v1"
	mediaTypeUI          = "application/vnd.klados.plugin.ui.v1+tar+gzip"
	mediaTypeDescriptors = "application/vnd.klados.plugin.descriptors.v1+tar+gzip"
	ociLayoutVersion     = "1.0.0"
)

const (
	storageFile    = "storage.json"
	previousSuffix = ".old"
)

// maxUnpacked bounds what an archive unpacks to: its largest file (MaxWasm)
// and room for the others.
var maxUnpacked int64 = 2 * MaxWasm

// unpackBudget is what may still be unpacked. A few megabytes of gzip, or a
// sparse tar entry, become as much as their author likes.
type unpackBudget int64

func (b *unpackBudget) read(entry io.Reader) ([]byte, error) {
	const header = 512
	if *b -= header; *b >= 0 {
		data, err := io.ReadAll(io.LimitReader(entry, int64(*b)+1))
		if *b -= unpackBudget(len(data)); *b >= 0 {
			return data, err
		}
	}
	return nil, errUnpacked
}

var errUnpacked = errors.New("it unpacks to more than a plugin may have")

var rename = os.Rename

var (
	pluginNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)
	digestPattern     = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

type ociLayout struct {
	ImageLayoutVersion string `json:"imageLayoutVersion"`
}

type ociDescriptor struct {
	MediaType string            `json:"mediaType"`
	Digest    string            `json:"digest"`
	Size      int64             `json:"size"`
	Title     string            `json:"title,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type ociManifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	MediaType     string          `json:"mediaType"`
	Config        ociDescriptor   `json:"config"`
	Layers        []ociDescriptor `json:"layers"`
}

type ociIndex struct {
	SchemaVersion int             `json:"schemaVersion"`
	MediaType     string          `json:"mediaType"`
	Manifests     []ociDescriptor `json:"manifests"`
}

// Pack creates an OCI Image Layout tar archive from a plugin directory.
// If compress is true, the output is gzip-compressed (.oci.tar.gz); otherwise .oci.tar.
// Returns the path to the created archive. Nothing outside of the directory is
// read or written, wherever a link of it or its manifest leads: the archive is
// made to be published.
func Pack(pluginDir string, compress bool) (string, error) {
	root, err := os.OpenRoot(pluginDir)
	if err != nil {
		return "", fmt.Errorf("opening the plugin: %w", err)
	}
	defer root.Close()
	manifestData, err := root.ReadFile("manifest.json")
	if err != nil {
		return "", fmt.Errorf("reading manifest.json: %w", err)
	}

	var pluginMeta struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(manifestData, &pluginMeta); err != nil {
		return "", fmt.Errorf("parsing manifest.json: %w", err)
	}

	var fullManifest struct {
		Extensions *struct {
			Enrichers *struct {
				Wasm string `json:"wasm"`
			} `json:"enrichers,omitempty"`
		} `json:"extensions,omitempty"`
	}
	_ = json.Unmarshal(manifestData, &fullManifest)

	blobs := map[string][]byte{}
	configDesc := addBlob(blobs, manifestData, mediaTypeConfig)

	var layers []ociDescriptor

	if fullManifest.Extensions != nil && fullManifest.Extensions.Enrichers != nil {
		wasmRelPath := fullManifest.Extensions.Enrichers.Wasm
		wasmData, err := root.ReadFile(wasmRelPath)
		if err != nil {
			return "", fmt.Errorf("reading wasm %q: %w", wasmRelPath, err)
		}
		wasmDesc := addBlob(blobs, wasmData, mediaTypeWasm)
		wasmDesc.Title = wasmRelPath
		layers = append(layers, wasmDesc)
	}

	for _, layer := range packedDirs {
		dirs := slices.DeleteFunc(slices.Clone(layer.dirs), func(dir string) bool {
			_, err := root.Stat(dir)
			return err != nil
		})
		if len(dirs) == 0 {
			continue
		}
		data, err := dirsToTarGz(root.FS(), dirs)
		if err != nil {
			return "", fmt.Errorf("archiving %s: %w", strings.Join(dirs, " and "), err)
		}
		layers = append(layers, addBlob(blobs, data, layer.mediaType))
	}

	ociMan := ociManifest{
		SchemaVersion: 2,
		MediaType:     "application/vnd.oci.image.manifest.v1+json",
		Config:        configDesc,
		Layers:        layers,
	}
	ociManData, err := json.Marshal(ociMan)
	if err != nil {
		return "", fmt.Errorf("marshaling OCI manifest: %w", err)
	}
	ociManDesc := addBlob(blobs, ociManData, "application/vnd.oci.image.manifest.v1+json")
	ociManDesc.Labels = map[string]string{"org.opencontainers.image.title": pluginMeta.Name}

	index := ociIndex{
		SchemaVersion: 2,
		MediaType:     "application/vnd.oci.image.index.v1+json",
		Manifests:     []ociDescriptor{ociManDesc},
	}
	indexData, err := json.Marshal(index)
	if err != nil {
		return "", fmt.Errorf("marshaling OCI index: %w", err)
	}

	layoutData, _ := json.Marshal(ociLayout{ImageLayoutVersion: ociLayoutVersion})

	ext := ".oci.tar"
	if compress {
		ext = ".oci.tar.gz"
	}
	out := pluginMeta.Name + "-" + pluginMeta.Version + ext
	outPath := filepath.Join(pluginDir, out)

	f, err := root.Create(out)
	if err != nil {
		return "", fmt.Errorf("creating archive: %w", err)
	}
	if err := errors.Join(writeArchive(f, compress, layoutData, indexData, blobs), f.Close()); err != nil {
		_ = root.Remove(out)
		return "", fmt.Errorf("writing archive: %w", err)
	}
	return outPath, nil
}

func writeArchive(w io.Writer, compress bool, layoutData, indexData []byte, blobs map[string][]byte) error {
	var gw *gzip.Writer
	if compress {
		gw = gzip.NewWriter(w)
		w = gw
	}
	tw := tar.NewWriter(w)
	for _, entry := range []struct {
		name string
		data []byte
	}{
		{"oci-layout", layoutData},
		{"index.json", indexData},
	} {
		if err := writeTarEntry(tw, entry.name, entry.data); err != nil {
			return err
		}
	}

	for digest, data := range blobs {
		if err := writeTarEntry(tw, "blobs/sha256/"+strings.TrimPrefix(digest, "sha256:"), data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if gw != nil {
		return gw.Close()
	}
	return nil
}

// Unpack extracts a plugin from an OCI tar archive into pluginsDir.
// Detects gzip compression automatically via magic bytes (1f 8b).
func Unpack(archivePath, pluginsDir string) error {
	entries, err := readArchiveEntries(archivePath)
	if err != nil {
		return err
	}

	indexData, ok := entries["index.json"]
	if !ok {
		return fmt.Errorf("index.json not found in archive")
	}
	var index ociIndex
	if err := json.Unmarshal(indexData, &index); err != nil {
		return fmt.Errorf("parsing index.json: %w", err)
	}
	if len(index.Manifests) == 0 {
		return fmt.Errorf("no manifests in index.json")
	}

	blobs := func(d string) []byte { return blobData(entries, d) }
	ociManData, err := verifiedBlob(blobs, index.Manifests[0])
	if err != nil {
		return fmt.Errorf("manifest blob: %w", err)
	}
	var ociMan ociManifest
	if err := json.Unmarshal(ociManData, &ociMan); err != nil {
		return fmt.Errorf("parsing OCI manifest: %w", err)
	}

	return extractPlugin(ociMan, blobs, pluginsDir)
}

// readArchiveEntries reads a .oci.tar or .oci.tar.gz into a name→bytes map.
func readArchiveEntries(archivePath string) (map[string][]byte, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("opening archive: %w", err)
	}
	defer f.Close()

	magic := make([]byte, 2)
	if _, err := io.ReadFull(f, magic); err != nil {
		return nil, fmt.Errorf("reading magic bytes: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seeking: %w", err)
	}

	var tr *tar.Reader
	if magic[0] == 0x1f && magic[1] == 0x8b {
		gr, err := gzip.NewReader(f)
		if err != nil {
			return nil, fmt.Errorf("creating gzip reader: %w", err)
		}
		defer gr.Close()
		tr = tar.NewReader(gr)
	} else {
		tr = tar.NewReader(f)
	}

	entries := map[string][]byte{}
	left := unpackBudget(maxUnpacked)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading tar entry: %w", err)
		}
		data, err := left.read(tr)
		if err != nil {
			return nil, fmt.Errorf("reading tar data for %s: %w", hdr.Name, err)
		}
		entries[hdr.Name] = data
	}
	return entries, nil
}

// extractPlugin stages a plugin from a parsed manifest + blob-lookup function and
// moves it into pluginsDir/<name> only once every blob and path has been accepted.
func extractPlugin(manifest ociManifest, blobs func(digest string) []byte, pluginsDir string) error {
	configData, err := verifiedBlob(blobs, manifest.Config)
	if err != nil {
		return fmt.Errorf("config blob: %w", err)
	}
	var pluginMeta struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(configData, &pluginMeta); err != nil {
		return fmt.Errorf("parsing plugin manifest: %w", err)
	}
	if !pluginNamePattern.MatchString(pluginMeta.Name) {
		return fmt.Errorf("invalid plugin name %q", pluginMeta.Name)
	}

	if err := os.MkdirAll(pluginsDir, 0o750); err != nil {
		return fmt.Errorf("creating plugins dir: %w", err)
	}
	staging, err := os.MkdirTemp(pluginsDir, ".install-*")
	if err != nil {
		return fmt.Errorf("creating staging dir: %w", err)
	}
	defer os.RemoveAll(staging)

	if err := stagePlugin(manifest, blobs, configData, staging); err != nil {
		return err
	}
	return activatePlugin(staging, filepath.Join(pluginsDir, pluginMeta.Name))
}

func stagePlugin(manifest ociManifest, blobs func(digest string) []byte, configData []byte, staging string) error {
	root, err := os.OpenRoot(staging)
	if err != nil {
		return fmt.Errorf("opening staging dir: %w", err)
	}
	defer root.Close()

	if err := root.WriteFile("manifest.json", configData, 0o640); err != nil {
		return fmt.Errorf("writing manifest.json: %w", err)
	}

	left := unpackBudget(maxUnpacked)
	for _, layer := range manifest.Layers {
		data, err := verifiedBlob(blobs, layer)
		if err != nil {
			return fmt.Errorf("layer blob: %w", err)
		}
		switch layer.MediaType {
		case mediaTypeWasm:
			wasmPath := layer.Title
			if wasmPath == "" {
				wasmPath = "plugin.wasm"
			}
			if !filepath.IsLocal(wasmPath) {
				return fmt.Errorf("invalid wasm path %q", wasmPath)
			}
			if err := root.MkdirAll(filepath.Dir(wasmPath), 0o750); err != nil {
				return fmt.Errorf("creating wasm parent dir: %w", err)
			}
			if err := root.WriteFile(wasmPath, data, 0o640); err != nil {
				return fmt.Errorf("writing wasm: %w", err)
			}
		case mediaTypeUI, mediaTypeDescriptors:
			if err := extractTarGz(data, root, &left); err != nil {
				return fmt.Errorf("extracting layer %s: %w", layer.MediaType, err)
			}
		}
	}
	if _, err := root.Lstat(storageFile); err == nil {
		return fmt.Errorf("archive must not contain host-managed %s", storageFile)
	}
	return nil
}

// activatePlugin swaps staging into dest, carrying the previous install's
// host-managed storage file over and restoring both if the swap fails.
// The directory moves before the storage file so a debounced storage flush
// racing the swap fails on the missing dest instead of landing in the
// directory about to be deleted.
func activatePlugin(staging, dest string) error {
	info, err := os.Lstat(dest)
	if err != nil {
		if err := rename(staging, dest); err != nil {
			return fmt.Errorf("activating plugin: %w", err)
		}
		return nil
	}

	previous := staging + previousSuffix
	if err := rename(dest, previous); err != nil {
		return fmt.Errorf("moving previous install aside: %w", err)
	}

	carried := false
	if info.IsDir() {
		if st, err := os.Lstat(filepath.Join(previous, storageFile)); err == nil && st.Mode().IsRegular() {
			if err := rename(filepath.Join(previous, storageFile), filepath.Join(staging, storageFile)); err != nil {
				_ = rename(previous, dest)
				return fmt.Errorf("carrying over %s: %w", storageFile, err)
			}
			carried = true
		}
	}

	if err := rename(staging, dest); err != nil {
		if carried {
			_ = rename(filepath.Join(staging, storageFile), filepath.Join(previous, storageFile))
		}
		_ = rename(previous, dest)
		return fmt.Errorf("activating plugin: %w", err)
	}
	_ = os.RemoveAll(previous)
	return nil
}

func verifiedBlob(blobs func(digest string) []byte, desc ociDescriptor) ([]byte, error) {
	if !digestPattern.MatchString(desc.Digest) {
		return nil, fmt.Errorf("unsupported digest %q", desc.Digest)
	}
	data := blobs(desc.Digest)
	if data == nil {
		return nil, fmt.Errorf("blob not found: %s", desc.Digest)
	}
	h := sha256.Sum256(data)
	if "sha256:"+hex.EncodeToString(h[:]) != desc.Digest || int64(len(data)) != desc.Size {
		return nil, fmt.Errorf("blob %s does not match its descriptor", desc.Digest)
	}
	return data, nil
}

func addBlob(blobs map[string][]byte, data []byte, mediaType string) ociDescriptor {
	h := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(h[:])
	blobs[digest] = data
	return ociDescriptor{
		MediaType: mediaType,
		Digest:    digest,
		Size:      int64(len(data)),
	}
}

func blobData(entries map[string][]byte, digest string) []byte {
	return entries["blobs/sha256/"+strings.TrimPrefix(digest, "sha256:")]
}

// All paths inside are prefixed with tarPrefix (e.g. "ui").
type packedLayer struct {
	mediaType string
	dirs      []string
}

// packedDirs are the folders of a plugin that an archive has, by layer. The images
// of templates are in assets, their messages in strings.
var packedDirs = []packedLayer{{mediaTypeUI, []string{"ui", "assets", "strings"}}, {mediaTypeDescriptors, []string{"descriptors"}}}

// packed tells whether Pack takes a file or folder of the plugin along.
func packed(rel string) bool {
	top, _, _ := strings.Cut(path.Clean(rel), "/")
	return slices.ContainsFunc(packedDirs, func(l packedLayer) bool { return slices.Contains(l.dirs, top) })
}

// dirsToTarGz creates an in-memory tar+gzip of folders in root.
func dirsToTarGz(root fs.FS, dirs []string) ([]byte, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	for _, dir := range dirs {
		err := fs.WalkDir(root, dir, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := fs.ReadFile(root, file)
			if err != nil {
				return err
			}
			return writeTarEntry(tw, file, data)
		})
		if err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeTarEntry(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{
		Name: name,
		Mode: 0o640,
		Size: int64(len(data)),
	}); err != nil {
		return fmt.Errorf("writing tar header for %s: %w", name, err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("writing tar data for %s: %w", name, err)
	}
	return nil
}

func extractTarGz(data []byte, root *os.Root, left *unpackBudget) error {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("creating gzip reader: %w", err)
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("reading tar: %w", err)
		}
		if !filepath.IsLocal(hdr.Name) {
			return fmt.Errorf("invalid tar entry path %q", hdr.Name)
		}
		content, err := left.read(tr)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(hdr.Name, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(hdr.Name), 0o750); err != nil {
				return err
			}
			if err := root.WriteFile(hdr.Name, content, 0o640); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
		}
	}
	return nil
}
