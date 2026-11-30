package helm

import (
	"context"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/source"
)

// SourceFactory builds the realtime Source of VirtualGVR (section 5.1,
// "Virtual Sources"): a reflector over the release Secrets of the key's
// namespace whose Sink collapses revisions into one release object each, so
// releases get the same relist reconciliation as real objects. A
// "metadata.name=<release>" field selector keeps one release.
func SourceFactory(conn source.Connector, opts source.Options) realtime.SourceFactory {
	return func(key realtime.SourceKey, _ realtime.LoadStep) (realtime.Source, error) {
		secrets := realtime.SourceKey{
			Context:       key.Context,
			GVR:           "core.v1.secrets",
			Namespace:     key.Namespace,
			FieldSelector: "type=" + ReleaseSecretType,
		}
		only, _ := strings.CutPrefix(key.FieldSelector, "metadata.name=")
		return &releaseSource{inner: source.New(conn, secrets, opts), only: only}, nil
	}
}

type releaseSource struct {
	inner realtime.Source
	only  string
}

func (s *releaseSource) Run(ctx context.Context, sink realtime.Sink) {
	s.inner.Run(ctx, newReleaseSink(ctx, sink, s.only))
}

type releaseKey struct {
	namespace, name string
}

type revisionKey struct {
	releaseKey
	revision int
}

// releaseSink receives release Secrets and writes one virtual object per
// release. It keeps per revision only what the virtual object shows (the
// decoded release minus manifest, values and chart files), and the Secret's
// data never reaches the Store. Calls come from the Source's goroutine.
type releaseSink struct {
	ctx      context.Context
	out      realtime.Sink
	only     string
	releases map[releaseKey]map[int]revisionMeta
	secrets  map[string]revisionKey
}

func newReleaseSink(ctx context.Context, out realtime.Sink, only string) *releaseSink {
	s := &releaseSink{ctx: ctx, out: out, only: only}
	s.reset()
	return s
}

func (s *releaseSink) reset() {
	s.releases = map[releaseKey]map[int]revisionMeta{}
	s.secrets = map[string]revisionKey{}
}

func (s *releaseSink) BeginReplace() {
	s.reset()
	s.out.BeginReplace()
}

func (s *releaseSink) EndReplace(rv string) { s.out.EndReplace(rv) }

func (s *releaseSink) SetStatus(st realtime.Status) { s.out.SetStatus(st) }

func (s *releaseSink) Upsert(obj *unstructured.Unstructured) {
	var secret corev1.Secret
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &secret); err != nil {
		slox.Warn(s.ctx, "helm source: not a secret", "error", err)
		return
	}
	if secret.Type != ReleaseSecretType || secret.UID == "" {
		return
	}
	rel, err := DecodeRelease(&secret)
	if err != nil {
		slox.Warn(s.ctx, "helm source: release secret does not decode", "secret", secret.Name, "namespace", secret.Namespace, "error", err)
		return
	}
	if s.only != "" && rel.Name != s.only {
		return
	}
	key := revisionKey{releaseKey{rel.Namespace, rel.Name}, rel.Version}
	if prev, ok := s.secrets[string(secret.UID)]; ok && prev != key {
		s.forget(prev)
	}
	revs := s.releases[key.releaseKey]
	if revs == nil {
		revs = map[int]revisionMeta{}
		s.releases[key.releaseKey] = revs
	}
	var deployedAt time.Time
	if rel.Info != nil {
		deployedAt = rel.Info.LastDeployed
	}
	revs[rel.Version] = revisionMeta{rel: prune(rel), rev: rel.Version, deployedAt: deployedAt, rvSecret: secret.ResourceVersion}
	s.secrets[string(secret.UID)] = key
	s.emit(key.releaseKey)
}

func (s *releaseSink) Delete(uid, _ string) {
	key, ok := s.secrets[uid]
	if !ok {
		return
	}
	delete(s.secrets, uid)
	s.forget(key)
	s.emit(key.releaseKey)
}

func (s *releaseSink) forget(key revisionKey) {
	revs := s.releases[key.releaseKey]
	delete(revs, key.revision)
	if len(revs) == 0 {
		delete(s.releases, key.releaseKey)
	}
}

// emit writes the release's latest revision, or deletes the release when it
// has none left.
func (s *releaseSink) emit(key releaseKey) {
	revs := s.releases[key]
	if len(revs) == 0 {
		s.out.Delete(syntheticUID(key.namespace, key.name), "")
		return
	}
	var best revisionMeta
	first := true
	for _, m := range revs {
		if first || m.rev > best.rev || (m.rev == best.rev && m.deployedAt.After(best.deployedAt)) {
			best, first = m, false
		}
	}
	s.out.Upsert(&unstructured.Unstructured{Object: buildVirtualObject(&best)})
}

// prune keeps the fields buildVirtualObject reads.
func prune(rel *release.Release) *release.Release {
	out := &release.Release{Name: rel.Name, Namespace: rel.Namespace, Version: rel.Version}
	if rel.Info != nil {
		out.Info = &release.Info{Status: rel.Info.Status, LastDeployed: rel.Info.LastDeployed}
	}
	if rel.Chart != nil && rel.Chart.Metadata != nil {
		out.Chart = &chart.Chart{Metadata: &chart.Metadata{
			Name:       rel.Chart.Metadata.Name,
			Version:    rel.Chart.Metadata.Version,
			AppVersion: rel.Chart.Metadata.AppVersion,
		}}
	}
	return out
}
