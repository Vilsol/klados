package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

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
)

const (
	BulkOK       = "ok"
	BulkReplaced = "replaced"
	BulkGone     = "gone"
	BulkError    = "error"
)

// bulkActions names each operation in a refusal.
var bulkActions = map[BulkOp]string{BulkDelete: "deleting", BulkLabel: "labelling", BulkAnnotate: "annotating", BulkScale: "scaling"}

const bulkWorkers = 8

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
	// Label / annotate: keys to set and keys to remove.
	Set    map[string]string `json:"set"`
	Remove []string          `json:"remove"`
	// Scale: the new spec.replicas.
	Replicas *int64 `json:"replicas"`
}

type BulkResult struct {
	UID       string `json:"uid"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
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
// reported as they ended.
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

	results := make([]BulkResult, len(req.Targets))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(bulkWorkers, len(req.Targets)) {
		wg.Go(func() {
			for i := range next {
				t := req.Targets[i]
				results[i] = bulkResult(t, b.app.Serve(ctx, cluster.Request{Context: req.Context, Write: bulkActions[op]}, func(ctx context.Context, _ string) error {
					return req.apply(ctx, ri.Namespace(t.Namespace), op, t)
				}))
			}
		})
	}
feed:
	for i := range req.Targets {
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
	case BulkDelete:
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

func (req BulkRequest) apply(ctx context.Context, ri dynamic.ResourceInterface, op BulkOp, t BulkTarget) error {
	if op == BulkDelete {
		opts := metav1.DeleteOptions{
			Preconditions:     &metav1.Preconditions{UID: new(types.UID(t.UID))},
			PropagationPolicy: new(metav1.DeletePropagationBackground),
		}
		if req.Force {
			opts.GracePeriodSeconds = new(int64(0))
		}
		return ri.Delete(ctx, t.Name, opts)
	}
	_, err := ri.Patch(ctx, t.Name, types.MergePatchType, req.patch(op, t.UID), metav1.PatchOptions{})
	return err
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
	case apierrors.IsConflict(err), uidRejected(err):
		r.Status = BulkReplaced
	default:
		r.Status, r.Error = BulkError, err.Error()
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
