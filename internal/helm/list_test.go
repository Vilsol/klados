package helm

import (
	"context"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestBackend_List(t *testing.T) {
	lister := newFakeSecretLister()
	lister.rv = "100"
	lister.put("ctx1", "default", []corev1.Secret{
		makeReleaseSecret(t, "a", "default", 1, common.StatusDeployed, nil, ""),
		makeReleaseSecret(t, "a", "default", 2, common.StatusDeployed, nil, ""),
		makeReleaseSecret(t, "b", "default", 1, common.StatusDeployed, nil, ""),
	})
	b := NewBackend(lister)
	out, rv, err := b.List(context.Background(), "ctx1", "default")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "100", rv)
	testza.AssertEqual(t, 2, len(out))
	// "a" latest is rev 2.
	testza.AssertEqual(t, "a", out[0]["metadata"].(map[string]any)["name"])
	testza.AssertEqual(t, int64(2), out[0]["spec"].(map[string]any)["revision"])
}

func TestBackend_List_EmptyNamespace(t *testing.T) {
	lister := newFakeSecretLister()
	lister.put("ctx1", "", []corev1.Secret{
		makeReleaseSecret(t, "x", "ns1", 1, common.StatusDeployed, nil, ""),
		makeReleaseSecret(t, "y", "ns2", 1, common.StatusFailed, nil, ""),
	})
	b := NewBackend(lister)
	out, _, err := b.List(context.Background(), "ctx1", "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 2, len(out))
}

func TestBackend_List_ListerError(t *testing.T) {
	lister := newFakeSecretLister()
	lister.err = errors.New("boom")
	b := NewBackend(lister)
	_, _, err := b.List(context.Background(), "ctx1", "default")
	testza.AssertNotNil(t, err)
}

// Each Secret holds a whole chart: opening one release reads those of no other.
func TestBackend_GetReadsOneRelease(t *testing.T) {
	lister := newFakeSecretLister()
	lister.put("ctx1", "default", []corev1.Secret{
		makeReleaseSecret(t, "a", "default", 1, common.StatusDeployed, nil, ""),
		makeReleaseSecret(t, "a", "default", 2, common.StatusDeployed, nil, ""),
		makeReleaseSecret(t, "b", "default", 1, common.StatusDeployed, nil, ""),
	})
	b := NewBackend(lister)
	obj, err := b.Get(t.Context(), "ctx1", "default", "a")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, int64(2), obj["spec"].(map[string]any)["revision"])
	testza.AssertEqual(t, 2, lister.sent)
	_, err = b.Get(t.Context(), "ctx1", "default", "c")
	testza.AssertErrorIs(t, err, ErrReleaseNotFound)
}

// A release none of whose Secrets can be read is one, too. One that can be read is
// shown rather than a newer one that cannot.
func TestList_DamagedReleases(t *testing.T) {
	damaged := func(name string, revision int) corev1.Secret {
		s := makeReleaseSecret(t, name, "default", revision, common.StatusDeployed, nil, "")
		s.Data = map[string][]byte{"release": []byte("no base64!")}
		s.UID = types.UID(s.Name)
		return s
	}
	good := makeReleaseSecret(t, "half", "default", 1, common.StatusDeployed, nil, "")
	good.UID = "good"
	secrets := []corev1.Secret{damaged("lost", 1), damaged("lost", 2), good, damaged("half", 2)}
	want := map[string][]any{"lost": {"unreadable", int64(2)}, "half": {"deployed", int64(1)}}

	lister := newFakeSecretLister()
	lister.put("ctx1", "default", secrets)
	items, _, err := NewBackend(lister).List(t.Context(), "ctx1", "default")
	testza.AssertNoError(t, err)
	got := map[string][]any{}
	for _, o := range items {
		spec := o["spec"].(map[string]any)
		got[o["metadata"].(map[string]any)["name"].(string)] = []any{spec["status"], spec["revision"]}
	}
	testza.AssertEqual(t, want, got)
}

func TestHistoryLimit(t *testing.T) {
	revisions := func(from, to int) (out []*release.Release) {
		for v := from; v <= to; v++ {
			out = append(out, &release.Release{Version: v})
		}
		return out
	}
	testza.AssertEqual(t, 10, historyLimit(revisions(1, 3)))
	testza.AssertEqual(t, 10, historyLimit(revisions(8, 17)))
	testza.AssertEqual(t, 25, historyLimit(revisions(6, 30)), "it was installed with a larger one")
	testza.AssertEqual(t, 0, historyLimit(revisions(1, 30)), "nothing was ever deleted")
}
