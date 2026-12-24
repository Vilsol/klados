package helm

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
)

// secretLister abstracts the actual cluster list call. In tests we inject a
// canned list; in production Task 3 will wire the cluster.Manager-backed
// implementation.
type secretLister interface {
	ListSecrets(ctx context.Context, contextName, namespace, fieldSelector, labelSelector string) ([]corev1.Secret, string, error)
}

// Backend implements the virtual-backend shape that Task 3 will wire into the
// resource engine: List/Get over a synthetic GVR.
type Backend struct {
	secretLister secretLister
}

// NewBackend constructs a Helm Backend.
func NewBackend(lister secretLister) *Backend {
	return &Backend{
		secretLister: lister,
	}
}

// List returns the latest-revision virtual object for every release visible
// in (contextName, namespace). Pass namespace="" for all-namespaces.
//
// Return shape mirrors the existing resource engine: ([]map[string]any, resourceVersion, error).
func (b *Backend) List(ctx context.Context, contextName, namespace string) ([]map[string]any, string, error) {
	return b.list(ctx, contextName, namespace, "")
}

func (b *Backend) list(ctx context.Context, contextName, namespace, labelSelector string) ([]map[string]any, string, error) {
	secrets, rv, err := b.secretLister.ListSecrets(ctx, contextName, namespace, "type="+ReleaseSecretType, labelSelector)
	if err != nil {
		return nil, "", fmt.Errorf("helm list: %w", err)
	}
	out, err := NewAggregator().CollapseSnapshot(secrets)
	if err != nil {
		return nil, "", fmt.Errorf("helm collapse: %w", err)
	}
	return out, rv, nil
}
