package live

import (
	"errors"
	"time"

	"github.com/Vilsol/klados/spikes/pluginui/plugins"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// CertificateTemplate is cert-manager-ui's detail tab, loaded and compiled
// from spikes/pluginui/plugins.
func CertificateTemplate() (*tmpl.Compiled, error) {
	_, ts, err := plugins.LoadPlugin("cert-manager-ui")
	if err != nil {
		return nil, err
	}
	for _, c := range ts {
		if c.T.ID == "certificate-status" {
			return c, nil
		}
	}
	return nil, errors.New("no certificate-status template")
}

// Certificate is a Ready Certificate issued 60 days before now, valid for
// 90 days, renewing 10 days from now.
func Certificate(ns, name string, now time.Time) (map[string]any, error) {
	ts := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	day := 24 * time.Hour
	return map[string]any{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata":   map[string]any{"name": name, "namespace": ns, "creationTimestamp": ts(-90 * day), "generation": 3},
		"spec": map[string]any{
			"secretName": name, "commonName": "shop.example.com",
			"dnsNames":   []any{"shop.example.com", "www.shop.example.com"},
			"issuerRef":  map[string]any{"name": "letsencrypt-prod", "kind": "ClusterIssuer", "group": "cert-manager.io"},
			"privateKey": map[string]any{"algorithm": "ECDSA", "size": 256, "rotationPolicy": "Always"},
		},
		"status": map[string]any{
			"notBefore": ts(-60 * day), "notAfter": ts(30 * day), "renewalTime": ts(10 * day), "revision": 3,
			"conditions": []any{map[string]any{"type": "Ready", "status": "True", "reason": "Ready",
				"message": "Certificate is up to date and has not expired", "lastTransitionTime": ts(-60 * day)}},
		},
	}, nil
}
