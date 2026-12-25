package shell

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
)

// ForwardKinds are the kinds whose ports can be forwarded, with what they are
// called.
var ForwardKinds = [][2]string{
	{"core.v1.pods", "Pod"}, {"core.v1.services", "Service"}, {"apps.v1.deployments", "Deployment"}, {"apps.v1.statefulsets", "StatefulSet"},
	{"apps.v1.daemonsets", "DaemonSet"}, {"apps.v1.replicasets", "ReplicaSet"}, {"batch.v1.jobs", "Job"},
}

// CanForward says whether the ports of a kind can be forwarded.
func CanForward(gvr string) bool { return forwardKind(gvr) != "" }

func forwardKind(gvr string) string {
	for _, k := range ForwardKinds {
		if k[0] == gvr {
			return k[1]
		}
	}
	return ""
}

// NoForwards is why this client makes none, "" if it does.
func (s *Shell) NoForwards() string {
	if s.b.AllowsWrites() {
		return ""
	}
	return "Klados was started read-only: port-forwards need --allow-writes"
}

// Forwards are the port-forwards of the cluster on screen, those of config.json
// after those of this client.
func (s *Shell) Forwards() []backend.Forward { return s.forwards[s.Place().Context] }

// followForwards keeps those of a context, from the first time it is on screen: also
// while another one is, to tell of one that ends. follow ends that once the context
// is gone.
func (s *Shell) followForwards(id cluster.ContextID) {
	if _, ok := s.forwards[id]; ok || id == "" {
		return
	}
	ctx, end := context.WithCancel(s.ctx)
	s.forwards[id], s.unfollow[id] = nil, end
	s.b.WatchRights(ctx, id, s.opt.Changed)
	s.b.WatchForwards(ctx, id, func(now []backend.Forward) {
		before := map[string]backend.Forward{}
		for _, f := range s.forwards[id] {
			before[f.ID] = f
		}
		s.forwards[id] = now
		for _, f := range now {
			if f.Own && f.ForwardSpec != before[f.ID].ForwardSpec {
				s.toldForward(f, before[f.ID])
			}
		}
		s.Sidebar.rows = nil
		s.opt.Changed()
	})
}

// toldForward tells the news of one.
func (s *Shell) toldForward(f, before backend.Forward) {
	name := ForwardName(f)
	switch f.Status {
	case portforward.StatusActive:
		if s.toOpen[f.ID] && s.opt.OpenForward != nil {
			s.opt.OpenForward(f)
		}
		if before.Status != f.Status && before.ID != "" {
			s.Say(name + " is forwarded to " + ForwardAddress(f))
		}
	case portforward.StatusReconnecting:
		if f.Error != before.Error {
			s.Say("The port-forward of " + name + " tries again: " + f.Error)
		}
		return
	case portforward.StatusFailed, portforward.StatusTargetGone:
		if before.Status != f.Status && s.opt.ForwardEnded != nil {
			s.opt.ForwardEnded(f)
		}
	case portforward.StatusStopped: // by the user, unless it says why
		if f.Error != "" && f.Error != before.Error && before.ID != "" && s.opt.ForwardEnded != nil {
			s.opt.ForwardEnded(f)
		}
	default:
		return
	}
	delete(s.toOpen, f.ID)
}

// ChangeForward stops one, starts it again or removes it.
func (s *Shell) ChangeForward(f backend.Forward, to backend.ForwardChange) {
	s.b.ChangeForward(s.ctx, cluster.ContextID(f.ContextName), f.ID, to, func(err error) {
		if err != nil {
			s.Say("Not done: " + cluster.Cause(err))
		}
	})
}

// ForwardName is what is forwarded: "Service web:80".
func ForwardName(f backend.Forward) string {
	kind := forwardKind(f.TargetGVR)
	if kind == "" {
		kind = "Pod"
	}
	return kind + " " + f.TargetName + ":" + strconv.Itoa(f.RemotePort)
}

// ForwardAddress is where one listens: "localhost:8080".
func ForwardAddress(f backend.Forward) string {
	host := f.Address
	if host == "" {
		host = "localhost"
	}
	if f.LocalPort == 0 {
		return host + ", any free port"
	}
	return net.JoinHostPort(host, strconv.Itoa(f.LocalPort))
}

// ForwardPort is the local port of one, "…" while it has none.
func ForwardPort(f backend.Forward) string {
	if f.LocalPort == 0 {
		return "…"
	}
	return strconv.Itoa(f.LocalPort)
}

// ForwardURL is where a browser finds it, "" while that is not known.
func ForwardURL(f backend.Forward) string {
	if f.LocalPort == 0 {
		return ""
	}
	host := f.Address
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(f.LocalPort))
}

// ForwardState is its state in words, with their tone.
func ForwardState(f backend.Forward) (string, list.Tone) {
	switch f.Status {
	case portforward.StatusActive:
		return "active", list.OK
	case portforward.StatusConnecting:
		return "connecting", list.Info
	case portforward.StatusReconnecting:
		return "tries again", list.Warn
	case portforward.StatusWaiting:
		return "waits for the cluster", list.Warn
	case portforward.StatusTargetGone:
		return "target gone", list.Bad
	case portforward.StatusFailed:
		return "failed", list.Bad
	}
	if !f.Own {
		return "of the desktop app", list.Neutral
	}
	return "stopped", list.Neutral
}

// ForwardDraft is a port-forward that is made in a dialog. The texts are as they
// were typed.
type ForwardDraft struct {
	// Of is the object, whose name is typed if Free.
	Of   realtime.ObjectRef
	Free bool
	// Ports are those of the object, once Known; Trouble is why they are not.
	Ports   []backend.ForwardPort
	Known   bool
	Trouble string

	Remote, Local, Address string
	// Open has the browser open it once it is there.
	Open bool
	// Asks: whether it may listen where others reach it. Starting: it is made.
	Asks, Starting bool
	// Failed is why it was not made.
	Failed string

	typed bool // the port of the object, by the user
	s     *Shell
}

// SetRemote takes what the user typed for the port of the object.
func (d *ForwardDraft) SetRemote(text string) { d.Remote, d.typed = strings.TrimSpace(text), true }

// DraftForward begins one for an object, or, without a name, for one that is to be
// typed. remote is its port, 0 for one to choose.
func (s *Shell) DraftForward(of realtime.ObjectRef, remote int) *ForwardDraft {
	d := &ForwardDraft{Of: of, Free: of.Name == "", Open: true, s: s}
	if remote != 0 {
		d.Remote = strconv.Itoa(remote)
	}
	if !d.Free {
		s.b.ForwardPorts(s.ctx, of, func(ports []backend.ForwardPort, err error) {
			if d.Ports, d.Known = ports, true; err != nil {
				d.Trouble = "The ports could not be read: " + cluster.Cause(err)
			}
			if len(ports) > 0 && !d.typed && d.Remote == "" {
				d.Remote = strconv.Itoa(ports[0].Port)
			}
			s.opt.Changed()
		})
	}
	return d
}

// CopyForward begins one that is as another.
func (s *Shell) CopyForward(f backend.Forward) *ForwardDraft {
	gvr := f.TargetGVR
	if gvr == "" {
		gvr = "core.v1.pods"
	}
	d := s.DraftForward(realtime.ObjectRef{Context: f.ContextName, GVR: gvr, Namespace: f.Namespace, Name: f.TargetName}, f.RemotePort)
	if d.Address = f.Address; f.LocalPort != 0 {
		d.Local = strconv.Itoa(f.LocalPort)
	}
	return d
}

func port(text string, optional bool) (int, string) {
	if text = strings.TrimSpace(text); text == "" && optional {
		return 0, ""
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > 65535 {
		return 0, "A port is a number from 1 to 65535"
	}
	return n, ""
}

// Wrong is what is wrong with the port of the object, the local one and the
// address, "" for nothing.
func (d *ForwardDraft) Wrong() (remote, local, address string) {
	if d.Remote != "" {
		_, remote = port(d.Remote, false)
	}
	_, local = port(d.Local, true)
	if a := strings.TrimSpace(d.Address); a != "" && net.ParseIP(a) == nil {
		address = "An address is one like 127.0.0.1, 0.0.0.0 or ::1"
	}
	return remote, local, address
}

// Ready says whether it can be started.
func (d *ForwardDraft) Ready() bool {
	remote, local, address := d.Wrong()
	return remote+local+address == "" && d.Remote != "" && d.Of.Name != "" && d.Of.Namespace != "" && !d.Starting
}

// Reach says whom an address lets in besides this computer, "" for nobody.
func (d *ForwardDraft) Reach() string {
	ip := net.ParseIP(strings.TrimSpace(d.Address))
	switch {
	case ip == nil || ip.IsLoopback():
		return ""
	case ip.IsUnspecified():
		return "Everybody who can reach this computer over a network can use this port-forward, and with it " + d.Of.Name + ", as if they were you."
	}
	return "Everybody who can reach " + ip.String() + " can use this port-forward, and with it " + d.Of.Name + ", as if they were you."
}

// Start makes it, after a question if others could use it, and runs done once it is
// there.
func (d *ForwardDraft) Start(done func()) {
	if !d.Ready() {
		return
	}
	if d.Reach() != "" && !d.Asks {
		d.Asks = true
		return
	}
	remote, _ := port(d.Remote, false)
	local, _ := port(d.Local, true)
	spec := portforward.ForwardSpec{
		ContextName: d.Of.Context, Namespace: d.Of.Namespace, TargetKind: portforward.TargetKindSelector, TargetName: strings.TrimSpace(d.Of.Name), TargetGVR: d.Of.GVR,
		LocalPort: local, Address: strings.TrimSpace(d.Address), RemotePort: remote,
	}
	if d.Of.GVR == "core.v1.pods" {
		spec.TargetKind, spec.TargetGVR = portforward.TargetKindPod, ""
	}
	d.Asks, d.Starting, d.Failed = false, true, ""
	s := d.s
	s.followForwards(cluster.ContextID(d.Of.Context))
	s.b.StartForward(s.ctx, spec, func(f portforward.ForwardSpec, err error) {
		if d.Starting = false; err != nil {
			d.Failed = cluster.Cause(err)
			s.opt.Changed()
			return
		}
		own := backend.Forward{ForwardSpec: f, Own: true}
		if d.Open {
			s.toOpen[f.ID] = true
			for _, now := range s.forwards[cluster.ContextID(f.ContextName)] {
				if now.ID == f.ID { // its news came first
					s.toldForward(now, own)
				}
			}
		}
		s.Say(fmt.Sprintf("Forwarding %s", ForwardName(own)))
		done()
		s.opt.Changed()
	})
}
