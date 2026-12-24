package helm

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// fakeSecrets serves release Secrets through a ListerWatcher.
type fakeSecrets struct {
	mu      sync.Mutex
	secrets map[string]corev1.Secret
	rv      int
	watches []*watch.RaceFreeFakeWatcher
	opts    []metav1.ListOptions
}

func (f *fakeSecrets) unstructured(s corev1.Secret) *unstructured.Unstructured {
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&s)
	if err != nil {
		panic(err)
	}
	u := &unstructured.Unstructured{Object: m}
	u.SetAPIVersion("v1")
	u.SetKind("Secret")
	return u
}

func (f *fakeSecrets) put(s corev1.Secret) corev1.Secret {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rv++
	if s.UID == "" {
		s.UID = types.UID(s.Name)
	}
	s.ResourceVersion = string(rune('a'+f.rv%26)) + s.Name
	f.secrets[string(s.UID)] = s
	return s
}

func (f *fakeSecrets) emit(t watch.EventType, s corev1.Secret) {
	f.mu.Lock()
	ws := append([]*watch.RaceFreeFakeWatcher(nil), f.watches...)
	f.mu.Unlock()
	for _, w := range ws {
		if !w.IsStopped() {
			w.Action(t, f.unstructured(s))
		}
	}
}

func (f *fakeSecrets) lw() cache.ListerWatcher {
	return &cache.ListWatch{
		ListWithContextFunc: func(_ context.Context, opts metav1.ListOptions) (runtime.Object, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.opts = append(f.opts, opts)
			list := &unstructured.UnstructuredList{Object: map[string]any{"apiVersion": "v1", "kind": "SecretList"}}
			for _, s := range f.secrets {
				list.Items = append(list.Items, *f.unstructured(s))
			}
			list.SetResourceVersion("100")
			return list, nil
		},
		WatchFuncWithContext: func(context.Context, metav1.ListOptions) (watch.Interface, error) {
			w := watch.NewRaceFreeFake()
			f.mu.Lock()
			f.watches = append(f.watches, w)
			f.mu.Unlock()
			return w, nil
		},
	}
}

func (f *fakeSecrets) failWatches() {
	f.mu.Lock()
	ws := f.watches
	f.watches = nil
	f.mu.Unlock()
	for _, w := range ws {
		w.Action(watch.Error, &metav1.Status{Status: metav1.StatusFailure, Code: 410, Reason: metav1.StatusReasonExpired})
	}
}

type secretsConn struct {
	f    *fakeSecrets
	keys chan realtime.SourceKey
}

func (c secretsConn) API(key realtime.SourceKey) (source.API, error) {
	select {
	case c.keys <- key:
	default:
	}
	return source.FromListerWatcher(c.f.lw()), nil
}

func (c secretsConn) Changed(string) <-chan struct{} { return make(chan struct{}) }

func TestReleaseSourceCollapsesRevisionsAndReconciles(t *testing.T) {
	f := &fakeSecrets{secrets: map[string]corev1.Secret{}}
	a1 := f.put(makeReleaseSecret(t, "a", "ns", 1, common.StatusSuperseded, nil, "kind: ConfigMap"))
	a2 := f.put(makeReleaseSecret(t, "a", "ns", 2, common.StatusDeployed, nil, "kind: ConfigMap"))
	f.put(makeReleaseSecret(t, "b", "ns", 1, common.StatusDeployed, nil, ""))
	_ = a1

	opts := source.DefaultOptions()
	opts.WatchList = false
	opts.Backoff = wait.Backoff{Duration: 10 * time.Millisecond, Factor: 2, Steps: 1 << 30, Cap: 50 * time.Millisecond}
	conn := secretsConn{f: f, keys: make(chan realtime.SourceKey, 100)}
	proj := realtimetest.NewProjector()
	proj.SetColumns(VirtualGVR, []string{"metadata.name", "spec.revision", "spec.status"})
	stores := store.New(context.Background(), store.Config{
		Info:      realtimetest.NewClusterInfo(),
		Projector: proj,
		Sources:   source.NewFactory(conn, opts, map[string]realtime.SourceFactory{VirtualGVR: SourceFactory(conn, opts)}),
	})
	t.Cleanup(stores.Close)
	st, release, err := stores.Acquire(context.Background(), realtime.SourceKey{Context: "c", GVR: VirtualGVR, Namespace: "ns"})
	testza.AssertNoError(t, err)
	defer release()

	revision := func(name string) int64 {
		r := st.GetByName("ns", name)
		if r == nil {
			return -1
		}
		c, _ := r.Cell("spec.revision")
		return c.Int()
	}
	realtimetest.Eventually(t, "live", func() bool { return st.Status().State == realtime.StateLive })
	testza.AssertEqual(t, int64(2), revision("a"))
	testza.AssertEqual(t, int64(1), revision("b"))
	key := <-conn.keys
	testza.AssertEqual(t, "core.v1.secrets", key.GVR)
	testza.AssertEqual(t, "type="+ReleaseSecretType, key.FieldSelector)
	rec := st.GetByName("ns", "a")
	testza.AssertEqual(t, syntheticUID("ns", "a"), rec.UID)
	testza.AssertFalse(t, strings.Contains(string(rec.Object.JSON()), "ConfigMap"), "release payload reached the Store")

	// Rolling back by deleting the latest revision shows the previous one.
	// LIVE comes at the end of the list, before the watch opens.
	realtimetest.Eventually(t, "watching", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.watches) > 0
	})
	f.mu.Lock()
	delete(f.secrets, string(a2.UID))
	f.mu.Unlock()
	f.emit(watch.Deleted, a2)
	realtimetest.Eventually(t, "a back at revision 1", func() bool { return revision("a") == 1 })

	// b is uninstalled while the watch is down: the relist removes it.
	f.mu.Lock()
	for uid, s := range f.secrets {
		if strings.Contains(s.Name, ".b.") {
			delete(f.secrets, uid)
		}
	}
	f.mu.Unlock()
	f.failWatches()
	realtimetest.Eventually(t, "b gone", func() bool { return st.GetByName("ns", "b") == nil })
	testza.AssertEqual(t, int64(1), revision("a"))
}

func TestReleaseSinkKeepsOneRelease(t *testing.T) {
	rec := &recordingSink{objs: map[string]*unstructured.Unstructured{}}
	s := newReleaseSink(context.Background(), rec, "a")
	f := &fakeSecrets{secrets: map[string]corev1.Secret{}}
	for _, sec := range []corev1.Secret{
		f.put(makeReleaseSecret(t, "a", "ns", 1, common.StatusDeployed, nil, "")),
		f.put(makeReleaseSecret(t, "b", "ns", 1, common.StatusDeployed, nil, "")),
	} {
		s.Upsert(f.unstructured(sec))
	}
	testza.AssertLen(t, rec.objs, 1)
	testza.AssertNotNil(t, rec.objs[syntheticUID("ns", "a")])
}

// Deletes of release Secrets from the watch: a non-latest revision changes
// nothing, the latest one brings back the previous, the last one removes the
// release.
func TestReleaseSinkFollowsRevisionDeletes(t *testing.T) {
	rec := &recordingSink{objs: map[string]*unstructured.Unstructured{}}
	s := newReleaseSink(context.Background(), rec, "")
	f := &fakeSecrets{secrets: map[string]corev1.Secret{}}
	var revs []corev1.Secret
	for r := 1; r <= 3; r++ {
		sec := f.put(makeReleaseSecret(t, "a", "ns", r, common.StatusDeployed, nil, ""))
		revs = append(revs, sec)
		s.Upsert(f.unstructured(sec))
	}
	revision := func() any {
		o := rec.objs[syntheticUID("ns", "a")]
		if o == nil {
			return nil
		}
		v, _, _ := unstructured.NestedFieldNoCopy(o.Object, "spec", "revision")
		return v
	}
	testza.AssertEqual(t, int64(3), revision())
	s.Delete(string(revs[0].UID), "")
	testza.AssertEqual(t, int64(3), revision())
	s.Delete(string(revs[2].UID), "")
	testza.AssertEqual(t, int64(2), revision())
	s.Delete(string(revs[1].UID), "")
	testza.AssertNil(t, revision())
}

type recordingSink struct {
	objs map[string]*unstructured.Unstructured
}

func (r *recordingSink) BeginReplace()                       {}
func (r *recordingSink) EndReplace(string)                   {}
func (r *recordingSink) SetStatus(realtime.Status)           {}
func (r *recordingSink) Delete(uid, _ string)                { delete(r.objs, uid) }
func (r *recordingSink) Upsert(o *unstructured.Unstructured) { r.objs[string(o.GetUID())] = o }
