package helm

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
)

func makeReleaseSecret(t *testing.T, name, ns string, rev int, status common.Status, values map[string]any, manifest string) corev1.Secret {
	t.Helper()
	rel := &release.Release{
		Name:      name,
		Namespace: ns,
		Version:   rev,
		Manifest:  manifest,
		Chart: &chart.Chart{
			Metadata: &chart.Metadata{
				Name:       name + "-chart",
				Version:    "1.2.3",
				AppVersion: "9.9.9",
			},
			Values: map[string]any{},
		},
		Config: values,
		Info: &release.Info{
			Status:        status,
			LastDeployed:  time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Add(time.Duration(rev) * time.Hour),
			FirstDeployed: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			Description:   "test",
		},
	}
	data, err := EncodeRelease(rel)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("sh.helm.release.v1.%s.v%d", name, rev),
			Namespace: ns,
			Labels: map[string]string{
				"name":    name,
				"owner":   "helm",
				"status":  string(status),
				"version": strconv.Itoa(rev),
			},
			ResourceVersion: fmt.Sprintf("rv-%s-%d", name, rev),
		},
		Type: ReleaseSecretType,
		Data: map[string][]byte{"release": data},
	}
}

// fakeSecretLister is an in-memory secretLister.
type fakeSecretLister struct {
	mu  sync.Mutex
	by  map[string][]corev1.Secret // key: contextName + "/" + namespace
	rv  string
	err error
	// sent counts the Secrets that were read.
	sent int
}

func newFakeSecretLister() *fakeSecretLister {
	return &fakeSecretLister{by: map[string][]corev1.Secret{}, rv: "1"}
}

func (f *fakeSecretLister) put(contextName, namespace string, secrets []corev1.Secret) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.by[contextName+"/"+namespace] = secrets
}

func (f *fakeSecretLister) ListSecrets(_ context.Context, contextName, namespace, _, selector string) ([]corev1.Secret, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, "", f.err
	}
	sel, err := labels.Parse(selector)
	if err != nil {
		return nil, "", err
	}
	all := f.by[contextName+"/"+namespace]
	out := make([]corev1.Secret, 0, len(all))
	for _, s := range all {
		if (namespace == "" || s.Namespace == namespace) && sel.Matches(labels.Set(s.Labels)) {
			f.sent++
			out = append(out, s)
		}
	}
	return out, f.rv, nil
}

// fakeResourceGetter implements resourceGetter for owned_test.go.
type fakeResourceGetter struct {
	mu      sync.Mutex
	exists  map[string]bool             // key: gvr|ns|name
	byLabel map[string][]map[string]any // key: gvr|ns
	kinds   []Kind
	unasked map[string]bool // Get fails for these names
}

var errUnasked = errors.New("forbidden")

func newFakeResourceGetter() *fakeResourceGetter {
	return &fakeResourceGetter{
		exists:  map[string]bool{},
		byLabel: map[string][]map[string]any{},
		kinds: []Kind{
			{"apps.v1.deployments", "Deployment", true},
			{"core.v1.services", "Service", true},
			{"core.v1.configmaps", "ConfigMap", true},
		},
	}
}

func (f *fakeResourceGetter) Get(_ context.Context, _ string, gvr, ns, name string) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unasked[name] {
		return nil, errUnasked
	}
	if !f.exists[gvr+"|"+ns+"|"+name] {
		return nil, nil
	}
	return map[string]any{}, nil
}

// ListByLabel applies the selector to the objects' labels, as the API
// server does.
func (f *fakeResourceGetter) ListByLabel(_ context.Context, _, gvr, ns, selector string) ([]map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sel, err := labels.Parse(selector)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, obj := range f.byLabel[gvr+"|"+ns] {
		if sel.Matches(labels.Set((&unstructured.Unstructured{Object: obj}).GetLabels())) {
			out = append(out, obj)
		}
	}
	return out, nil
}

func (f *fakeResourceGetter) Kinds(_ string) []Kind { return f.kinds }

// syntheticUIDStr mirrors the production helper for use in test assertions.
func syntheticUIDStr(ns, name string) string {
	h := sha1.Sum([]byte(ns + "/" + name))
	return hex.EncodeToString(h[:])
}
