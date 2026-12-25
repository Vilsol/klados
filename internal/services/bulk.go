package services

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/util/retry"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
)

// Bulk runs one action over a frozen list of objects (docs/REALTIME_REDESIGN.md
// section 10.5). Every request carries the object's UID, so an object deleted
// and recreated under the same name in the meantime is never touched.
type Bulk struct {
	ctx        context.Context
	app        *AppService
	dynamicFor func(contextName string) (dynamic.Interface, error)
}

type BulkOp string

const (
	BulkDelete   BulkOp = "delete"
	BulkLabel    BulkOp = "label"
	BulkAnnotate BulkOp = "annotate"
	BulkScale    BulkOp = "scale"
	BulkRestart  BulkOp = "restart"

	// Of the page of one object, by the UID as the others.
	BulkPause     BulkOp = "pause"
	BulkResume    BulkOp = "resume"
	BulkRollback  BulkOp = "rollback"
	BulkCordon    BulkOp = "cordon"
	BulkUncordon  BulkOp = "uncordon"
	BulkExpand    BulkOp = "expand"
	BulkTrigger   BulkOp = "trigger"
	BulkSuspend   BulkOp = "suspend"
	BulkUnsuspend BulkOp = "unsuspend"
)

const (
	BulkOK       = "ok"
	BulkReplaced = "replaced"
	BulkGone     = "gone"
	BulkError    = "error"
)

// bulkActions names each operation in a refusal.
var bulkActions = map[BulkOp]string{
	BulkDelete: "deleting", BulkLabel: "labelling", BulkAnnotate: "annotating", BulkScale: "scaling", BulkRestart: "restarting",
	BulkPause: "pausing a rollout", BulkResume: "resuming a rollout", BulkRollback: "rolling back", BulkCordon: "cordoning a node", BulkUncordon: "uncordoning a node",
	BulkExpand: "expanding a volume claim", BulkTrigger: "triggering a cron job", BulkSuspend: "suspending a cron job", BulkUnsuspend: "resuming a cron job",
}

const bulkWorkers = 8

// bulkGrace is how long the calls under way may take to end once the caller
// has left.
const bulkGrace = 10 * time.Second

var (
	ErrReadOnly    = errors.New("the cluster is read-only")
	ErrBulkInvalid = errors.New("invalid bulk request")
)

type BulkTarget struct {
	UID       string `json:"uid"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

type BulkRequest struct {
	Context string       `json:"context"`
	GVR     string       `json:"gvr"`
	Targets []BulkTarget `json:"targets"`
	// Delete: zero grace period.
	Force bool `json:"force"`
	// Delete: what becomes of the objects they own; empty is Background.
	Propagation metav1.DeletionPropagation `json:"propagation"`
	// Label / annotate: keys to set and keys to remove.
	Set    map[string]string `json:"set"`
	Remove []string          `json:"remove"`
	// Scale: the new spec.replicas.
	Replicas *int64 `json:"replicas"`
	// Rollback: the revision, 0 for the one before the current.
	Revision int64 `json:"revision"`
	// Expand: the new size.
	Size string `json:"size"`
	// Each is given every result as it comes, by any goroutine.
	Each func(BulkResult) `json:"-"`
}

type BulkResult struct {
	UID       string `json:"uid"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	// Err is what Error says, for a caller in this process: a *ReadOnlyError,
	// a *cluster.UncertainWriteError, or the context's error for a target that
	// was never begun.
	Err error `json:"-"`
}

func NewBulk(ctx context.Context, app *AppService, dynamicFor func(contextName string) (dynamic.Interface, error)) *Bulk {
	return &Bulk{ctx: ctx, app: app, dynamicFor: dynamicFor}
}

// NewBulkForApp wires Bulk to app's cluster connections.
func NewBulkForApp(app *AppService) *Bulk {
	return NewBulk(app.Ctx(), app, func(contextName string) (dynamic.Interface, error) {
		conn, err := app.ClusterManager().GetConnection(contextName)
		if err != nil {
			return nil, err
		}
		return conn.Dynamic, nil
	})
}

// Run applies op to every target and returns one result per target, in
// target order. It errors only when nothing was attempted: ErrReadOnly (a
// *ReadOnlyError naming the cluster), ErrBulkInvalid, or no connection to
// the cluster. Every item goes through AppService.Serve on its own: once
// read-only turns on or the cluster goes down, the ones not yet started are
// refused (BulkError with the refusal), and the ones already sent are
// reported as they ended. So are they when ctx ends, which begins no more.
func (b *Bulk) Run(ctx context.Context, op BulkOp, req BulkRequest) ([]BulkResult, error) {
	if err := req.validate(op); err != nil {
		return nil, err
	}
	if err := b.app.CheckWritable(req.Context, bulkActions[op]); err != nil {
		return nil, err
	}
	gvr, err := resource.ParseGVR(req.GVR)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBulkInvalid, err)
	}
	dyn, err := b.dynamicFor(req.Context)
	if err != nil {
		return nil, err
	}
	ri := dyn.Resource(gvr)

	// A write that is cut off may take effect all the same, so those under way
	// when ctx ends get a while to be answered.
	calls, cut := context.WithCancel(context.WithoutCancel(ctx))
	defer cut()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(bulkGrace, cut) })()

	results := make([]BulkResult, len(req.Targets))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(bulkWorkers, len(req.Targets)) {
		wg.Go(func() {
			for i := range next {
				t := req.Targets[i]
				results[i] = bulkResult(t, b.app.Serve(calls, cluster.Request{Context: req.Context, Write: bulkActions[op]}, func(ctx context.Context, _ string) error {
					return b.apply(ctx, req, ri.Namespace(t.Namespace), op, t)
				}))
				if req.Each != nil {
					req.Each(results[i])
				}
			}
		})
	}
feed:
	for i := range req.Targets {
		if ctx.Err() != nil {
			break
		}
		select {
		case next <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()

	counts := map[string]int{}
	for i, r := range results {
		if r.Status == "" {
			results[i] = bulkResult(req.Targets[i], ctx.Err())
		}
		counts[results[i].Status]++
	}
	slox.Info(b.ctx, "bulk action", "op", op, "context", req.Context, "gvr", req.GVR, "targets", len(req.Targets),
		"ok", counts[BulkOK], "replaced", counts[BulkReplaced], "gone", counts[BulkGone], "errors", counts[BulkError])
	return results, nil
}

func (req BulkRequest) validate(op BulkOp) error {
	if req.Context == "" || req.GVR == "" {
		return fmt.Errorf("%w: context and gvr are required", ErrBulkInvalid)
	}
	for _, t := range req.Targets {
		if t.UID == "" || t.Name == "" {
			return fmt.Errorf("%w: every target needs a uid and a name", ErrBulkInvalid)
		}
	}
	switch op {
	case BulkRestart, BulkPause, BulkResume, BulkRollback, BulkCordon, BulkUncordon, BulkTrigger, BulkSuspend, BulkUnsuspend:
	case BulkExpand:
		if req.Size == "" {
			return fmt.Errorf("%w: a size is required", ErrBulkInvalid)
		}
	case BulkDelete:
		switch req.Propagation {
		case "", metav1.DeletePropagationBackground, metav1.DeletePropagationForeground, metav1.DeletePropagationOrphan:
		default:
			return fmt.Errorf("%w: unknown propagation %q", ErrBulkInvalid, req.Propagation)
		}
	case BulkLabel, BulkAnnotate:
		if len(req.Set) == 0 && len(req.Remove) == 0 {
			return fmt.Errorf("%w: nothing to set or remove", ErrBulkInvalid)
		}
	case BulkScale:
		if req.Replicas == nil || *req.Replicas < 0 {
			return fmt.Errorf("%w: replicas must be zero or more", ErrBulkInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown operation %q", ErrBulkInvalid, op)
	}
	return nil
}

func (b *Bulk) apply(ctx context.Context, req BulkRequest, ri dynamic.ResourceInterface, op BulkOp, t BulkTarget) error {
	service := &ResourceService{ctx: ctx, appService: b.app}
	switch op {
	case BulkDelete:
		opts := metav1.DeleteOptions{
			Preconditions:     &metav1.Preconditions{UID: new(types.UID(t.UID))},
			PropagationPolicy: new(cmp.Or(req.Propagation, metav1.DeletePropagationBackground)),
		}
		if req.Force {
			opts.GracePeriodSeconds = new(int64(0))
		}
		return ri.Delete(ctx, t.Name, opts)
	case BulkRollback:
		return service.rollbackToRevision(req.Context, req.GVR, t.Namespace, t.Name, types.UID(t.UID), req.Revision)
	case BulkTrigger:
		return service.triggerCronJob(req.Context, t.Namespace, t.Name, types.UID(t.UID))
	case BulkScale:
		if b.app.scalesBy(ctx, req.Context, req.GVR, ObjectName{t.Namespace, t.Name}, "", "scale") == "scale" {
			return scaleCustom(ctx, ri, t, *req.Replicas)
		}
	case BulkExpand:
		claim, err := ri.Get(ctx, t.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := sameObject(claim, types.UID(t.UID)); err != nil {
			return err
		}
		if err := canExpand(claim.Object, t.Name, req.Size); err != nil {
			return err
		}
	}
	_, err := ri.Patch(ctx, t.Name, types.MergePatchType, req.patch(op, t.UID), metav1.PatchOptions{})
	return err
}

// scaleCustom goes through the scale subresource: where a custom kind keeps
// its replicas is its own affair. The subresource takes no UID, but the version
// that was looked at; when that was changed meanwhile nothing was done, and it
// looks again.
func scaleCustom(ctx context.Context, ri dynamic.ResourceInterface, t BulkTarget, replicas int64) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		scale, err := ri.Get(ctx, t.Name, metav1.GetOptions{}, "scale")
		if err != nil {
			return err
		}
		if string(scale.GetUID()) != t.UID {
			return errReplaced
		}
		raw, _ := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": scale.GetResourceVersion()}, "spec": map[string]any{"replicas": replicas}})
		_, err = ri.Patch(ctx, t.Name, types.MergePatchType, raw, metav1.PatchOptions{}, "scale")
		return err
	})
}

// errReplaced: the object of that name is not the one that was meant.
var errReplaced = errors.New("another object has taken its name")

// sameObject refuses an object that is not the one with uid, "" for any.
func sameObject(o metav1.Object, uid types.UID) error {
	if uid != "" && o.GetUID() != uid {
		return errReplaced
	}
	return nil
}

// patch is a JSON merge patch carrying metadata.uid: the API server refuses
// it when the live object has another UID, because the field is immutable.
func (req BulkRequest) patch(op BulkOp, uid string) []byte {
	meta := map[string]any{"uid": uid}
	body := map[string]any{"metadata": meta}
	switch op {
	case BulkLabel, BulkAnnotate:
		changes := map[string]any{}
		for k, v := range req.Set {
			changes[k] = v
		}
		for _, k := range req.Remove {
			changes[k] = nil
		}
		if op == BulkLabel {
			meta["labels"] = changes
		} else {
			meta["annotations"] = changes
		}
	case BulkScale:
		body["spec"] = map[string]any{"replicas": *req.Replicas}
	case BulkRestart:
		at := map[string]any{"kubectl.kubernetes.io/restartedAt": time.Now().UTC().Format(time.RFC3339)}
		body["spec"] = map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": at}}}
	case BulkPause, BulkResume:
		body["spec"] = map[string]any{"paused": op == BulkPause}
	case BulkSuspend, BulkUnsuspend:
		body["spec"] = map[string]any{"suspend": op == BulkSuspend}
	case BulkCordon, BulkUncordon:
		body["spec"] = map[string]any{"unschedulable": op == BulkCordon}
	case BulkExpand:
		body["spec"] = map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": req.Size}}}
	}
	raw, _ := json.Marshal(body)
	return raw
}

func bulkResult(t BulkTarget, err error) BulkResult {
	r := BulkResult{UID: t.UID, Namespace: t.Namespace, Name: t.Name, Status: BulkOK}
	switch {
	case err == nil:
	case apierrors.IsNotFound(err):
		r.Status = BulkGone
	case errors.Is(err, errReplaced), apierrors.IsConflict(err), uidRejected(err):
		r.Status = BulkReplaced
	default:
		r.Status, r.Error, r.Err = BulkError, err.Error(), err
	}
	return r
}

func uidRejected(err error) bool {
	if !apierrors.IsInvalid(err) {
		return false
	}
	status, ok := errors.AsType[*apierrors.StatusError](err)
	if !ok || status.ErrStatus.Details == nil {
		return false
	}
	for _, c := range status.ErrStatus.Details.Causes {
		if c.Field == "metadata.uid" {
			return true
		}
	}
	return false
}
