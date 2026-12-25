// Package volume is the volume browser without its drawing: a helper pod that has
// a volume mounted, from the wish for it to its end. The shell in it is one of
// podshell's, for the window to open once the pod runs.
package volume

import (
	"context"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/pods"
)

// Options of a Browser.
type Options struct {
	// With is what is not as in the settings.
	With config.VolumeBrowserConfig
	// Changed runs whenever something here has changed.
	Changed func()
	// Ready runs each time that a pod runs, and a shell can be opened in it.
	Ready func(pod realtime.ObjectRef, container string)
	// Lost runs when the pod could not be deleted after Close.
	Lost func(pod string, err error)
}

// Browser is that of one volume claim. It belongs to the UI goroutine.
type Browser struct {
	Claim realtime.ObjectRef

	ctx context.Context
	b   backend.Backend
	opt Options

	pod     backend.VolumePod // zero until it was made
	seen    pods.Pod
	unwatch context.CancelFunc
	busy    bool // a pod is being made
	ready   bool
	closed  bool
	err     error // why there is none
}

// Open makes the pod. ctx is that of the window.
func Open(ctx context.Context, b backend.Backend, claim realtime.ObjectRef, opt Options) *Browser {
	v := &Browser{Claim: claim, ctx: ctx, b: b, opt: opt, unwatch: func() {}}
	v.Again()
	return v
}

// Again makes another pod in place of the one there is, or was.
func (v *Browser) Again() {
	if v.busy || v.closed {
		return
	}
	v.unwatch()
	instead := v.pod.ID
	v.pod, v.seen, v.busy, v.ready, v.err = backend.VolumePod{}, pods.Pod{}, true, false, nil
	v.b.BrowseVolume(v.ctx, v.Claim, v.opt.With, instead, func(pod backend.VolumePod, err error) {
		v.busy, v.pod, v.err = false, pod, err
		if v.closed {
			v.leave()
			return
		}
		if err == nil {
			v.watch()
		}
		v.opt.Changed()
	})
	v.opt.Changed()
}

func (v *Browser) watch() {
	var ctx context.Context
	ctx, v.unwatch = context.WithCancel(v.ctx)
	there := false
	v.b.WatchObject(ctx, v.pod.Ref, func(o backend.Object) {
		if there = there || o.Record != nil; !there {
			return // the watch does not know it yet
		}
		if !v.seen.Read(o) {
			return
		}
		if !v.ready && v.runs() {
			v.ready = true
			v.opt.Ready(v.pod.Ref, v.seen.Containers[0].Name)
		}
		v.opt.Changed()
	})
}

func (v *Browser) runs() bool {
	return !v.seen.Gone && len(v.seen.Containers) > 0 && v.seen.Containers[0].State.Running != nil
}

// Close deletes the pod, now or as soon as it was made.
func (v *Browser) Close() {
	v.closed = true
	v.unwatch()
	if !v.busy {
		v.leave()
	}
}

func (v *Browser) leave() {
	if v.pod.ID == "" {
		return
	}
	v.b.LeaveVolume(v.ctx, v.pod.ID, func(err error) {
		if err != nil {
			v.opt.Lost(v.pod.Ref.Name, err)
		}
	})
}

// Pod is what the pod is called, "" until it was made, and Ready whether it runs
// or did.
func (v *Browser) Pod() string { return v.pod.Ref.Name }
func (v *Browser) Ready() bool { return v.ready }

// Says is how far it is, or what went wrong with it: "" while the pod runs. Then,
// or if nothing is wrong, there is nothing to do but wait.
func (v *Browser) Says() (text string, tone list.Tone) {
	switch {
	case v.err != nil:
		return "The helper pod could not be made: " + cluster.Cause(v.err), list.Bad
	case v.pod.ID == "":
		return "Making a helper pod that has the volume mounted…", list.Info
	case v.seen.Gone:
		return "The helper pod is not there any more", list.Bad
	case v.seen.Over != "":
		return "The helper pod has ended: " + v.seen.Over, list.Bad
	case v.runs():
		return "", list.Info
	case len(v.seen.Containers) > 0 && v.seen.Containers[0].State != (pods.Container{}).State:
		what, bad := v.seen.Containers[0].Says()
		text = "The helper pod does not run yet: " + strings.TrimPrefix(what, v.seen.Containers[0].Name+" is waiting to start: ")
		if bad {
			return text, list.Bad
		}
		return text, list.Info
	case v.seen.Unscheduled != "":
		return "The helper pod has no node yet: " + v.seen.Unscheduled, list.Warn
	}
	return "Waiting for the helper pod to start…", list.Info
}
