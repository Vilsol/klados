package synthetic

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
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
		v["payload"] = c.value(o, 1, c.cfg.HelmPayloadBytes)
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
