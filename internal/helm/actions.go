package helm

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/kube"
	ri "helm.sh/helm/v4/pkg/release"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
)

// ErrOperationInProgress is returned when a verb is invoked against a release
// that already has another verb running.
var ErrOperationInProgress = errors.New("helm: operation in progress for this release")

// defaultTimeout is the helm command's: without any, hooks fail at once.
const defaultTimeout = 5 * time.Minute

// RollbackOpts captures the subset of Helm rollback options surfaced by klados.
type RollbackOpts struct {
	// From is the revision that must be the latest, 0 for any.
	From         int
	Wait         bool
	Timeout      time.Duration
	DisableHooks bool
	// Force takes over the fields that others changed since: without it, one that
	// the revision has another value for ends the rollback with a conflict.
	Force bool
	// Prune deletes the oldest revisions, as many as historyLimit says.
	Prune bool
	// Stop ends the wait for hooks and workloads, nil for never.
	Stop context.Context
}

// UninstallOpts captures the subset of Helm uninstall options surfaced by klados.
type UninstallOpts struct {
	// From is the revision that must be the latest, 0 for any.
	From         int
	Wait         bool
	Timeout      time.Duration
	DisableHooks bool
	KeepHistory  bool
	// Stop ends the wait for hooks, nil for never.
	Stop context.Context
}

// TestOpts captures the subset of Helm test options surfaced by klados.
type TestOpts struct {
	Timeout time.Duration
	Filters []string
	// Stop ends the wait for the tests, nil for never.
	Stop context.Context
}

// TestResult is returned from a synchronous helm-test run.
type TestResult struct {
	Phase string
	Logs  string
}

// actionRunner abstracts the bottom of the Helm action stack so tests can
// avoid building a real *action.Configuration. Production wires through the
// realRunner implementation below.
type actionRunner interface {
	Rollback(ctx context.Context, contextName, ns, releaseName string, version int, opts RollbackOpts) error
	Uninstall(ctx context.Context, contextName, ns, releaseName string, opts UninstallOpts) error
	Test(ctx context.Context, contextName, ns, releaseName string, opts TestOpts) (TestResult, error)
}

// Actions wraps the Helm verbs with klados conventions: per-release mutexes
// (TryLock), context-aware logging, and an injection seam for tests.
type Actions struct {
	runner actionRunner

	mu    sync.Mutex
	locks map[lockKey]*sync.Mutex
}

type lockKey struct {
	ctx     string
	ns      string
	release string
}

// NewActions wires real Helm action implementations.
func NewActions(getterFn func(ctx context.Context, contextName, namespace string) (genericclioptions.RESTClientGetter, error), logHandler slog.Handler) *Actions {
	return newActionsWithRunner(&realRunner{getterFn: getterFn, logHandler: logHandler})
}

func newActionsWithRunner(runner actionRunner) *Actions {
	return &Actions{runner: runner, locks: map[lockKey]*sync.Mutex{}}
}

// lockFor returns the mutex guarding a given (ctx, ns, release). Lazy-init.
func (a *Actions) lockFor(k lockKey) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if m, ok := a.locks[k]; ok {
		return m
	}
	m := &sync.Mutex{}
	a.locks[k] = m
	return m
}

func (a *Actions) tryAcquire(k lockKey) (func(), error) {
	m := a.lockFor(k)
	if !m.TryLock() {
		return nil, ErrOperationInProgress
	}
	return func() { m.Unlock() }, nil
}

// Rollback invokes helm rollback for (ctx, ns, releaseName) at the given
// revision.
func (a *Actions) Rollback(ctx context.Context, contextName, ns, releaseName string, version int, opts RollbackOpts) error {
	release, err := a.tryAcquire(lockKey{contextName, ns, releaseName})
	if err != nil {
		return err
	}
	defer release()
	return a.runner.Rollback(ctx, contextName, ns, releaseName, version, opts)
}

// Uninstall invokes helm uninstall for (ctx, ns, releaseName).
func (a *Actions) Uninstall(ctx context.Context, contextName, ns, releaseName string, opts UninstallOpts) error {
	release, err := a.tryAcquire(lockKey{contextName, ns, releaseName})
	if err != nil {
		return err
	}
	defer release()
	return a.runner.Uninstall(ctx, contextName, ns, releaseName, opts)
}

// Test runs helm-test against the release and returns the aggregated result
// after completion. Logs are bulk-read, not streamed.
func (a *Actions) Test(ctx context.Context, contextName, ns, releaseName string, opts TestOpts) (TestResult, error) {
	release, err := a.tryAcquire(lockKey{contextName, ns, releaseName})
	if err != nil {
		return TestResult{}, err
	}
	defer release()
	return a.runner.Test(ctx, contextName, ns, releaseName, opts)
}

// realRunner is the production actionRunner: builds *action.Configuration
// and dispatches to helm.sh/helm/v4/pkg/action.
type realRunner struct {
	getterFn   func(ctx context.Context, contextName, namespace string) (genericclioptions.RESTClientGetter, error)
	logHandler slog.Handler
}

// operation is one action of Helm on a release.
type operation struct {
	*action.Configuration
	log *discreet
	// revisions are those that Helm can read, the oldest first.
	revisions []*release.Release
	pinned    *pinned
}

// begin makes the configuration of one operation. It is not cached: it carries ctx's
// marks, which are the operation's (cluster.ThroughOutages). from must be the latest
// revision, 0 for any, and to is the one to go back to, if there is one.
func (r *realRunner) begin(ctx context.Context, contextName, ns, name string, from, to int) (*operation, error) {
	if r.getterFn == nil {
		return nil, errors.New("helm: action runner not fully configured")
	}
	getter, err := r.getterFn(ctx, contextName, ns)
	if err != nil {
		return nil, err
	}
	op := &operation{log: &discreet{r.logHandler, &discreetState{}}}
	if op.Configuration, err = newConfiguration(getter, ns, op.log); err != nil {
		return nil, err
	}
	history, err := op.Releases.History(name)
	if err != nil {
		return nil, err
	}
	for _, rel := range history {
		if rel := releaseToV1(ctx, rel); rel != nil {
			op.revisions = append(op.revisions, rel)
		}
	}
	if len(op.revisions) == 0 {
		return nil, ErrReleaseNotFound
	}
	slices.SortFunc(op.revisions, func(a, b *release.Release) int { return a.Version - b.Version })
	latest := op.revisions[len(op.revisions)-1]
	if from != 0 && latest.Version != from {
		return nil, ChangedError(latest.Version)
	}
	op.pinned = &pinned{Driver: op.Releases.Driver, latest: latest.Version}
	op.Releases.Driver = op.pinned
	concerned := slices.DeleteFunc(slices.Clone(op.revisions), func(rel *release.Release) bool { return rel != latest && rel.Version != to })
	op.log.redact.Store(new(Redactor(concerned...)))
	return op, nil
}

// failed is err without what the Secrets of the release hold.
func (op *operation) failed(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, driver.ErrReleaseExists) {
		return &redactedError{"another Helm made a revision at the same moment. Nothing was done; look at the release again", err}
	}
	return &redactedError{(*op.log.redact.Load())(err.Error()), err}
}

// pinned are the revisions of a release for an action that was meant for its latest:
// Helm looks by itself which one that is, and may find another one.
type pinned struct {
	driver.Driver
	latest int
	// made is the revision that the action wrote, and lost says that what became of it
	// could not be written.
	made *release.Release
	lost bool
}

func (p *pinned) Create(key string, rel ri.Releaser) error {
	made, _ := rel.(*release.Release)
	if made != nil && made.Version != p.latest+1 {
		return ChangedError(made.Version - 1)
	}
	if err := p.Driver.Create(key, rel); err != nil {
		return err
	}
	p.made = made
	return nil
}

func (p *pinned) Update(key string, rel ri.Releaser) error {
	err := p.Driver.Update(key, rel)
	if r, _ := rel.(*release.Release); r != nil && r == p.made {
		p.lost = err != nil
	}
	return err
}

// ChangedError says at which revision a release is, which is not the one that an
// action was meant for.
type ChangedError int

func (e ChangedError) Error() string {
	return fmt.Sprintf("the release is at revision %d by now. Nothing was done; look at it again", int(e))
}

// defaultHistory is what the helm command keeps of a release.
const defaultHistory = 10

// historyLimit is how many revisions are kept, 0 for all of them. No release says with
// which limit it was installed: one that has more than the helm command keeps, and
// has lost none, has a larger one or none.
func historyLimit(revisions []*release.Release) int {
	n := len(revisions)
	if n > defaultHistory && revisions[n-1].Version == n {
		return 0
	}
	return max(n, defaultHistory)
}

func (r *realRunner) Rollback(ctx context.Context, contextName, ns, releaseName string, version int, opts RollbackOpts) error {
	op, err := r.begin(ctx, contextName, ns, releaseName, opts.From, version)
	if err != nil {
		return err
	}
	rb := action.NewRollback(op.Configuration)
	rb.Version = version
	rb.Timeout = cmp.Or(opts.Timeout, defaultTimeout)
	rb.DisableHooks = opts.DisableHooks
	rb.WaitStrategy = pickWaitStrategy(opts.Wait)
	rb.ForceConflicts = opts.Force
	if opts.Prune {
		rb.MaxHistory = historyLimit(op.revisions)
	}
	rb.WaitOptions = waitUntil(opts.Stop)
	err = op.failed(stopped(rb.Run(releaseName), opts.Stop))
	// After a failed hook Helm leaves its revision as if it still worked on it, and
	// refuses every upgrade from then on. So it does with one that it could not write to.
	if made := op.pinned.made; err != nil && made != nil {
		pending := made.Info.Status == common.StatusPendingRollback
		if pending {
			made.SetStatus(common.StatusFailed, fmt.Sprintf("Rollback %q failed: %s", releaseName, err))
		}
		if pending || op.pinned.lost {
			if err := r.record(ctx, contextName, ns, op); err != nil {
				slox.Warn(ctx, "helm: what became of a rollback could not be written", "release", releaseName, "namespace", ns, "error", op.failed(err))
			}
		}
	}
	return err
}

// recordWithin is how long record tries.
const recordWithin = 15 * time.Second

// record writes what became of the revision that an action made. The connection of the
// action may be closed: when the kubeconfig or the check of the certificate changes,
// klados makes another one, which is there in a moment.
func (r *realRunner) record(ctx context.Context, contextName, ns string, op *operation) error {
	err := op.Releases.Update(op.pinned.made)
	for until := time.Now().Add(recordWithin); err != nil && apierrors.ReasonForError(err) == metav1.StatusReasonUnknown && time.Now().Before(until); {
		time.Sleep(200 * time.Millisecond)
		getter, gone := r.getterFn(ctx, contextName, ns)
		if gone != nil {
			continue
		}
		again, broken := newConfiguration(getter, ns, op.log)
		if broken != nil {
			return broken
		}
		err = again.Releases.Update(op.pinned.made)
	}
	return err
}

// waitUntil has Helm wait no longer than ctx, nil for as long as it does.
func waitUntil(ctx context.Context) []kube.WaitOption {
	if ctx == nil {
		return nil
	}
	return []kube.WaitOption{kube.WithWaitContext(ctx)}
}

// stopped is err, which says so if it is because stop ended the wait.
func stopped(err error, stop context.Context) error {
	if err != nil && stop != nil && stop.Err() != nil {
		return fmt.Errorf("%w: %w", context.Cause(stop), err)
	}
	return err
}

func (r *realRunner) Uninstall(ctx context.Context, contextName, ns, releaseName string, opts UninstallOpts) error {
	op, err := r.begin(ctx, contextName, ns, releaseName, opts.From, 0)
	if err != nil {
		return err
	}
	un := action.NewUninstall(op.Configuration)
	un.Timeout = cmp.Or(opts.Timeout, defaultTimeout)
	un.DisableHooks = opts.DisableHooks
	un.KeepHistory = opts.KeepHistory
	un.WaitStrategy = pickWaitStrategy(opts.Wait)
	un.WaitOptions = waitUntil(opts.Stop)
	if _, err = un.Run(releaseName); err != nil && op.log.why != nil {
		err = fmt.Errorf("%w: %w", err, op.log.why)
	}
	return op.failed(stopped(err, opts.Stop))
}

func (r *realRunner) Test(ctx context.Context, contextName, ns, releaseName string, opts TestOpts) (TestResult, error) {
	op, err := r.begin(ctx, contextName, ns, releaseName, 0, 0)
	if err != nil {
		return TestResult{}, err
	}
	tst := action.NewReleaseTesting(op.Configuration)
	tst.Namespace = ns
	tst.Timeout = cmp.Or(opts.Timeout, defaultTimeout)
	if len(opts.Filters) > 0 {
		tst.Filters = map[string][]string{action.IncludeNameFilter: opts.Filters}
	}
	tst.WaitOptions = waitUntil(opts.Stop)
	reli, shutdown, err := tst.Run(releaseName)
	err = op.failed(err)
	if shutdown != nil {
		defer func() { _ = shutdown() }()
	}
	relV1 := releaseToV1(ctx, reli)
	phase := testPhase(relV1, opts.Filters)
	if err != nil && phase != "Failure" {
		return TestResult{Phase: "Error"}, err
	}
	var buf bytes.Buffer
	if err != nil {
		fmt.Fprintln(&buf, err)
	}
	if relV1 != nil {
		if err := tst.GetPodLogs(&buf, relV1); err != nil {
			fmt.Fprintln(&buf, err)
		}
	}
	return TestResult{Phase: phase, Logs: buf.String()}, nil
}

// releaseToV1 unwraps the action package's Releaser interface into the v1
// concrete type used elsewhere in this package. Returns nil if the underlying
// concrete type isn't v1.
func releaseToV1(ctx context.Context, r any) *release.Release {
	if v, ok := r.(*release.Release); ok || r == nil {
		return v
	}
	slox.Warn(ctx, "helm: ReleaseTesting.Run returned unexpected release type", "type", fmt.Sprintf("%T", r))
	return nil
}

// testPhase is what the release's tests, or only those of a name, ended with,
// "None" if it has none.
func testPhase(rel *release.Release, only []string) string {
	phase := "None"
	if rel == nil {
		return phase
	}
	for _, h := range rel.Hooks {
		if !slices.Contains(h.Events, release.HookTest) || h.LastRun.Phase == "" || len(only) > 0 && !slices.Contains(only, h.Name) {
			continue
		}
		if h.LastRun.Phase == release.HookPhaseFailed {
			return "Failure"
		}
		phase = "Success"
	}
	return phase
}

func pickWaitStrategy(wait bool) kube.WaitStrategy {
	if wait {
		return kube.StatusWatcherStrategy
	}
	return kube.HookOnlyStrategy
}
