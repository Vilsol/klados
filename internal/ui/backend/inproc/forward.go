package inproc

import (
	"context"
	"errors"
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/backend"
)

var errNoForwards = errors.New("Klados was started read-only: port-forwards need --allow-writes, as a tunnel is no read")

func (b *Backend) forwards() *portforward.Manager { return b.app.PortForwardManager() }

func (b *Backend) WatchForwards(ctx context.Context, id cluster.ContextID, fn func([]backend.Forward)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		for _, topic := range []string{fmt.Sprintf("portforward:%s:updated", id), "config:followed"} {
			defer b.hub.On(topic, func([]byte) { p.poke() })()
		}
		p.poke()
		follow(ctx, b, p, func() []backend.Forward {
			var out []backend.Forward
			for _, f := range b.forwards().ForwardStates(string(id)) {
				out = append(out, backend.Forward{ForwardSpec: f, Own: true})
			}
			for _, f := range inFile[[]config.SavedPortForward](b, "portForwards/"+string(id)) {
				out = append(out, backend.Forward{ForwardSpec: portforward.ForwardSpec{
					ID: f.ID, ContextName: string(id), Namespace: f.Namespace, TargetKind: portforward.TargetKind(f.TargetKind), TargetName: f.TargetName, TargetGVR: f.TargetGVR,
					LocalPort: f.LocalPort, Address: f.Address, RemotePort: f.RemotePort, Enabled: f.Enabled, Status: portforward.StatusStopped,
				}})
			}
			return out
		}, slices.Equal, fn)
	})
}

func (b *Backend) StartForward(ctx context.Context, f portforward.ForwardSpec, fn func(portforward.ForwardSpec, error)) {
	type answer struct {
		f   portforward.ForwardSpec
		err error
	}
	once(ctx, b, func(context.Context) (a answer) {
		if a.err = errNoForwards; b.writes {
			a.f, a.err = b.forwards().Start(f)
		}
		return a
	}, func(a answer) { fn(a.f, a.err) })
}

func (b *Backend) ChangeForward(ctx context.Context, id cluster.ContextID, forward string, to backend.ForwardChange, fn func(error)) {
	once(ctx, b, func(context.Context) error {
		m := b.forwards()
		switch to {
		case backend.StopForward:
			return m.Disable(string(id), forward)
		case backend.RemoveForward:
			return m.RemoveSavedForward(string(id), forward)
		}
		if !b.writes {
			return errNoForwards
		}
		_, err := m.Enable(string(id), forward)
		return err
	}, fn)
}

// keepForwards has the session follow the port-forwards. None is to run at the next
// start.
func (b *Backend) keepForwards(ctx context.Context) {
	p := newPoker()
	defer b.hub.On("config:updated", func([]byte) { p.poke() })()
	kept := b.savedForwards()
	keep := func() {
		if now := b.savedForwards(); !deepEqual(now, kept) {
			kept = now
			b.session.Update(func(s *session.Session) { s.PortForwards = now })
		}
	}
	for {
		select {
		case <-ctx.Done():
			keep()
			return
		case <-p:
			keep()
		}
	}
}

func (b *Backend) savedForwards() map[string][]config.SavedPortForward {
	out := map[string][]config.SavedPortForward{}
	b.settings.Read(func(c *config.Config) {
		for id, forwards := range c.PortForwards {
			out[id] = slices.Clone(forwards)
			for i := range out[id] {
				out[id][i].Enabled = false
			}
		}
	})
	return out
}

func (b *Backend) ForwardPorts(ctx context.Context, ref realtime.ObjectRef, fn func([]backend.ForwardPort, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) ([]backend.ForwardPort, error) {
		obj, err := b.resource.For(ctx).GetResourceRaw(id, ref.GVR, ref.Namespace, ref.Name)
		if err != nil {
			return nil, err
		}
		return portsOf(ref.GVR, obj)
	}, fn)
}

// portsOf are the TCP ports of a Service, a pod, or what makes pods.
func portsOf(gvr string, obj map[string]any) ([]backend.ForwardPort, error) {
	var out []backend.ForwardPort
	convert := runtime.DefaultUnstructuredConverter.FromUnstructured
	tcp := func(p corev1.Protocol) bool { return p == "" || p == corev1.ProtocolTCP }
	if gvr == "core.v1.services" {
		var svc corev1.Service
		err := convert(obj, &svc)
		for _, p := range svc.Spec.Ports {
			if tcp(p.Protocol) {
				out = append(out, backend.ForwardPort{Port: int(p.Port), Name: p.Name})
			}
		}
		return out, err
	}
	var spec corev1.PodSpec
	if gvr == "core.v1.pods" {
		var pod corev1.Pod
		if err := convert(obj, &pod); err != nil {
			return nil, err
		}
		spec = pod.Spec
	} else {
		var workload struct {
			Spec struct {
				Template corev1.PodTemplateSpec `json:"template"`
			} `json:"spec"`
		}
		if err := convert(obj, &workload); err != nil {
			return nil, err
		}
		spec = workload.Spec.Template.Spec
	}
	for _, c := range spec.Containers {
		for _, p := range c.Ports {
			if tcp(p.Protocol) {
				out = append(out, backend.ForwardPort{Port: int(p.ContainerPort), Name: p.Name, Container: c.Name})
			}
		}
	}
	return out, nil
}
