package synthetic

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"
)

// Secrets (docs/REALTIME_REDESIGN.md, sections 22.2 and 22.10): Opaque
// Secrets with three short keys, kubernetes.io/tls Secrets as cert-manager
// writes them, and Helm release Secrets as Helm writes them, one data key
// release holding the gzipped release twice base64-encoded (once by Helm,
// once by the API), random so it compresses as poorly as the real one.

const (
	helmType = "helm.sh/release.v1"
	// Revisions each synthetic Helm release keeps.
	helmRevisions = 3
)

type helmRef struct {
	release, version, revisions int
}

func (r helmRef) name() string {
	return fmt.Sprintf("sh.helm.release.v1.%s.v%d", r.releaseName(), r.version)
}

func (r helmRef) releaseName() string { return fmt.Sprintf("release-%05d", r.release) }

// helmRelease reports whether Secret i is a Helm release Secret: HelmSecrets
// of the first Count[GVRSecrets] indexes, spread evenly among the others.
func (c *Cluster) helmRelease(i int) (helmRef, bool) {
	n, h := c.cfg.count(GVRSecrets), c.cfg.HelmSecrets
	if h <= 0 || i < 0 || i >= n {
		return helmRef{}, false
	}
	k := i * h / n
	if (i+1)*h/n == k {
		return helmRef{}, false
	}
	release := k / helmRevisions
	return helmRef{release: release, version: k%helmRevisions + 1, revisions: min(helmRevisions, h-release*helmRevisions)}, true
}

// helmIndex is the index of the Helm release Secret called name.
func (c *Cluster) helmIndex(name string) (int, error) {
	var release, version int
	if _, err := fmt.Sscanf(name, "sh.helm.release.v1.release-%d.v%d", &release, &version); err != nil {
		return 0, err
	}
	n, h := c.cfg.count(GVRSecrets), c.cfg.HelmSecrets
	k := release*helmRevisions + version - 1
	if h <= 0 || version < 1 || version > helmRevisions || k < 0 || k >= h {
		return 0, errors.New("no such Helm release Secret")
	}
	return ((k+1)*n+h-1)/h - 1, nil
}

func (c *Cluster) secretType(i int) string {
	if typ, ok := c.secretTypes.Load(i); ok {
		return typ.(string)
	}
	if _, ok := c.helmRelease(i); ok {
		return helmType
	}
	if c.tls(i) {
		return "kubernetes.io/tls"
	}
	return "Opaque"
}

// tls reports whether Secret i, not a Helm release Secret, is a TLS Secret:
// every third of those.
func (c *Cluster) tls(i int) bool {
	n, h := c.cfg.count(GVRSecrets), c.cfg.HelmSecrets
	if h > 0 && i < n {
		// Less the Helm release Secrets before it.
		i -= i * h / n
	}
	return i%3 == 0
}

// noise is random bytes base64-encoded twice, at least size long, without
// padding, so any slice of it whose length is a multiple of 4 is base64.
func noise(size int) string {
	m := (size + 15) / 16
	raw := make([]byte, 9*m)
	rng := rand.New(rand.NewPCG(0x5ec, 0x2e7))
	for i := range raw {
		raw[i] = byte(rng.Uint32())
	}
	once := base64.StdEncoding.EncodeToString(raw)
	return base64.StdEncoding.EncodeToString([]byte(once))
}

// value is a size-byte slice of the noise, the same for the same object,
// generation and salt.
func (c *Cluster) value(o object, salt uint64, size int) string {
	c.noiseOnce.Do(func() { c.noise = noise(max(4<<20, 2*c.cfg.HelmPayloadBytes)) })
	size &^= 3
	h := uint64(o.index)*0x9e3779b97f4a7c15 ^ uint64(o.gen)*0xc2b2ae3d27d4eb4f ^ salt*0x165667b19e3779f9
	h ^= h >> 31
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 29
	off := int(h%uint64(len(c.noise)-size+1)) &^ 3
	return c.noise[off : off+size]
}

// releasePayload is the release value as the API serves it: base64 of
// Helm's base64 of the gzipped release JSON, which decodes as Helm's does.
// The manifest is noise that makes the value HelmPayloadBytes long (rounded
// down to a multiple of 16, never shorter than the release needs); the gzip
// stream stores it uncompressed, so rendering costs a CRC and two encodings.
func (c *Cluster) releasePayload(o object, r helmRef, v map[string]string) string {
	deployed, _ := strconv.ParseInt(v["modifiedAt"], 10, 64)
	at := time.Unix(deployed, 0).UTC().Format(time.RFC3339)
	head := fmt.Sprintf(`{"name":%q,"namespace":%q,"version":%d,"info":{"first_deployed":%q,"last_deployed":%q,"description":"Upgrade complete","status":%q},"chart":{"metadata":{"name":"chart-%d","version":"1.%d.0","appVersion":"2.%d"}},"manifest":"`,
		r.releaseName(), v["namespace"], r.version, v["created"], at, v["status"], r.release%5, r.version, o.gen)
	const tail = `"}`
	// 16 served bytes are 12 of Helm's base64 and 9 of gzip.
	gzLen := c.cfg.HelmPayloadBytes / 16 * 9
	blocks := 1
	for gzLen-18-5*blocks > 65535*blocks {
		blocks++
	}
	jsonLen := gzLen - 18 - 5*blocks
	filler := c.value(o, 1, max(0, jsonLen-len(head)-len(tail)))
	doc := head + filler + tail + strings.Repeat(" ", max(0, jsonLen-len(head)-len(filler)-len(tail)))
	inner := base64.StdEncoding.EncodeToString(storedGzip([]byte(doc)))
	return base64.StdEncoding.EncodeToString([]byte(inner))
}

// storedGzip is a gzip stream of data in stored (uncompressed) deflate
// blocks: 18 bytes plus 5 per block of up to 65535 bytes.
func storedGzip(data []byte) []byte {
	out := make([]byte, 0, len(data)+18+5*(len(data)/65535+1))
	out = append(out, 0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0xff)
	rest := data
	for {
		n := min(len(rest), 65535)
		final := byte(0)
		if n == len(rest) {
			final = 1
		}
		out = append(out, final, byte(n), byte(n>>8), ^byte(n), ^byte(n>>8))
		out = append(out, rest[:n]...)
		rest = rest[n:]
		if final == 1 {
			break
		}
	}
	out = binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(data))
	return binary.LittleEndian.AppendUint32(out, uint32(len(data)))
}

var helmSecretTemplate = newForm(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","labels":{"modifiedAt":"{{modifiedAt}}","name":"{{releaseName}}","owner":"helm","status":"{{status}}","version":"{{version}}"},"managedFields":[{"manager":"helm","operation":"Update","apiVersion":"v1","time":"{{created}}","fieldsType":"FieldsV1","fieldsV1":{"f:data":{".":{},"f:release":{}},"f:metadata":{"f:labels":{".":{},"f:modifiedAt":{},"f:name":{},"f:owner":{},"f:status":{},"f:version":{}}},"f:type":{}}}]},"type":"helm.sh/release.v1","data":{"release":"{{payload}}"}}`)

var opaqueSecretTemplate = newForm(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","labels":{"app.kubernetes.io/name":"{{app}}","team":"{{team}}"},"managedFields":[{"manager":"kubectl-create","operation":"Update","apiVersion":"v1","time":"{{created}}","fieldsType":"FieldsV1","fieldsV1":{"f:data":{".":{},"f:password":{},"f:url":{},"f:username":{}},"f:metadata":{"f:labels":{".":{},"f:app.kubernetes.io/name":{},"f:team":{}}},"f:type":{}}}]},"type":"Opaque","data":{"password":"{{password}}","url":"{{url}}","username":"YWRtaW4="}}`)

var tlsSecretTemplate = newForm(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"{{name}}","namespace":"{{namespace}}","uid":"{{uid}}","resourceVersion":"{{rv}}","creationTimestamp":"{{created}}","labels":{"controller.cert-manager.io/fao":"true"},"annotations":{"cert-manager.io/alt-names":"{{name}}.example.com","cert-manager.io/certificate-name":"{{name}}","cert-manager.io/common-name":"{{name}}.example.com","cert-manager.io/issuer-kind":"ClusterIssuer","cert-manager.io/issuer-name":"letsencrypt"},"managedFields":[{"manager":"cert-manager-certificates-issuing","operation":"Update","apiVersion":"v1","time":"{{created}}","fieldsType":"FieldsV1","fieldsV1":{"f:data":{".":{},"f:ca.crt":{},"f:tls.crt":{},"f:tls.key":{}},"f:metadata":{"f:annotations":{".":{},"f:cert-manager.io/alt-names":{},"f:cert-manager.io/certificate-name":{},"f:cert-manager.io/common-name":{},"f:cert-manager.io/issuer-kind":{},"f:cert-manager.io/issuer-name":{}},"f:labels":{".":{},"f:controller.cert-manager.io/fao":{}}},"f:type":{}}}]},"type":"kubernetes.io/tls","data":{"ca.crt":"","tls.crt":"{{crt}}","tls.key":"{{key}}"}}`)

// renderSecret counts the Helm payload bytes it renders to ct.
func (c *Cluster) renderSecret(b []byte, o object, meta bool, ct *counter) []byte {
	v := c.values(o)
	if r, ok := c.helmRelease(o.index); ok {
		v["releaseName"] = r.releaseName()
		v["version"] = strconv.Itoa(r.version)
		v["modifiedAt"] = strconv.FormatInt(epoch.Unix()+int64(o.index%86400+int(o.gen)*60), 10)
		v["status"] = "superseded"
		if r.version == r.revisions {
			v["status"] = "deployed"
			if r.release%7 == 3 {
				v["status"] = "failed"
			}
		}
		if meta {
			return helmSecretTemplate.render(b, v, true)
		}
		v["payload"] = c.releasePayload(o, r, v)
		if ct != nil {
			ct.payload.Add(int64(len(v["payload"])))
		}
		return helmSecretTemplate.render(b, v, false)
	}
	if c.tls(o.index) {
		v["crt"] = c.value(o, 2, 5868)
		v["key"] = c.value(o, 3, 2272)
		return tlsSecretTemplate.render(b, v, meta)
	}
	v["app"] = fmt.Sprintf("app-%05d", o.index)
	v["team"] = teams[o.index%len(teams)]
	v["password"] = c.value(o, 4, 24)
	v["url"] = c.value(o, 5, 64)
	return opaqueSecretTemplate.render(b, v, meta)
}
