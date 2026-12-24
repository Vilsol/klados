package helm

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

// fakeRunner records calls. A Rollback reports the release on entered and
// then waits for release to close, so concurrency tests observe lock
// contention without timing.
type fakeRunner struct {
	mu      sync.Mutex
	calls   []string
	entered chan string
	release chan struct{}
	rbErr   error
	unErr   error
	tstRes  TestResult
	tstErr  error
}

func (f *fakeRunner) Rollback(_ context.Context, ctxName, ns, rel string, version int, opts RollbackOpts) error {
	f.mu.Lock()
	f.calls = append(f.calls, "rollback")
	f.mu.Unlock()
	if f.entered != nil {
		f.entered <- rel
	}
	if f.release != nil {
		<-f.release
	}
	_ = ctxName
	_ = ns
	_ = rel
	_ = version
	_ = opts
	return f.rbErr
}

func (f *fakeRunner) Uninstall(_ context.Context, _, _, _ string, opts UninstallOpts) error {
	f.mu.Lock()
	f.calls = append(f.calls, "uninstall")
	f.mu.Unlock()
	_ = opts
	return f.unErr
}

func (f *fakeRunner) Test(_ context.Context, _, _, _ string, opts TestOpts) (TestResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "test")
	f.mu.Unlock()
	_ = opts
	return f.tstRes, f.tstErr
}

type fakeDeleter struct {
	mu        sync.Mutex
	deleted   []string
	deleteErr error
}

func (f *fakeDeleter) DeleteSecret(_ context.Context, contextName, ns, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, contextName+"/"+ns+"/"+name)
	return f.deleteErr
}

func TestActions_Rollback_Dispatches(t *testing.T) {
	r := &fakeRunner{}
	a := newActionsWithRunner(r, nil)
	err := a.Rollback(context.Background(), "ctx1", "default", "myrel", 3, RollbackOpts{Wait: true, Timeout: 5 * time.Minute, DisableHooks: true})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"rollback"}, r.calls)
}

func TestActions_Uninstall_Dispatches(t *testing.T) {
	r := &fakeRunner{}
	a := newActionsWithRunner(r, nil)
	err := a.Uninstall(context.Background(), "ctx1", "default", "myrel", UninstallOpts{KeepHistory: true})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"uninstall"}, r.calls)
}

func TestActions_Test_Dispatches(t *testing.T) {
	r := &fakeRunner{tstRes: TestResult{Phase: "Success", Logs: "ok"}}
	a := newActionsWithRunner(r, nil)
	res, err := a.Test(context.Background(), "ctx1", "default", "myrel", TestOpts{Timeout: time.Minute})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Success", res.Phase)
	testza.AssertEqual(t, "ok", res.Logs)
}

func TestActions_ConcurrentRollback_ReturnsInProgress(t *testing.T) {
	r := &fakeRunner{entered: make(chan string, 1), release: make(chan struct{})}
	d := &fakeDeleter{}
	a := newActionsWithRunner(r, d)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = a.Rollback(context.Background(), "ctx1", "default", "myrel", 1, RollbackOpts{})
	}()
	// The first rollback holds the release's lock while it runs.
	<-r.entered
	err := a.Rollback(context.Background(), "ctx1", "default", "myrel", 1, RollbackOpts{})
	testza.AssertTrue(t, errors.Is(err, ErrOperationInProgress))
	// Nor does its record go from under it.
	err = a.ForceDeleteReleaseSecret(context.Background(), "ctx1", "default", "myrel", 1)
	testza.AssertTrue(t, errors.Is(err, ErrOperationInProgress))
	testza.AssertLen(t, d.deleted, 0)
	close(r.release)
	wg.Wait()
}

func TestActions_DifferentReleases_DoNotContend(t *testing.T) {
	r := &fakeRunner{entered: make(chan string, 2), release: make(chan struct{})}
	a := newActionsWithRunner(r, nil)
	var wg sync.WaitGroup
	wg.Add(2)
	errs := make(chan error, 2)
	for _, rel := range []string{"rel-a", "rel-b"} {
		go func() {
			defer wg.Done()
			errs <- a.Rollback(context.Background(), "ctx1", "default", rel, 1, RollbackOpts{})
		}()
	}
	// Both rollbacks run at once: neither waits for the other to finish.
	for range 2 {
		select {
		case <-r.entered:
		case err := <-errs:
			t.Fatalf("a rollback ended while the other ran: %v", err)
		case <-time.After(30 * time.Second):
			t.Fatal("the two releases' rollbacks did not run at once")
		}
	}
	close(r.release)
	wg.Wait()
	testza.AssertNoError(t, <-errs)
	testza.AssertNoError(t, <-errs)
}

func TestActions_ForceDeleteReleaseSecret(t *testing.T) {
	d := &fakeDeleter{}
	a := newActionsWithRunner(&fakeRunner{}, d)
	err := a.ForceDeleteReleaseSecret(context.Background(), "ctx1", "default", "myrel", 4)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"ctx1/default/sh.helm.release.v1.myrel.v4"}, d.deleted)
}

func TestActions_ForceDeleteReleaseSecret_NoDeleter(t *testing.T) {
	a := newActionsWithRunner(&fakeRunner{}, nil)
	err := a.ForceDeleteReleaseSecret(context.Background(), "ctx1", "default", "myrel", 1)
	testza.AssertNotNil(t, err)
}
