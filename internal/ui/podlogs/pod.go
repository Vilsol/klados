package podlogs

import (
	"cmp"
	"encoding/json"
	"strconv"

	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// Kind of a container.
type Kind int

const (
	Main Kind = iota
	Init
	Ephemeral
)

// Container is one of the pod's, with what the kubelet says of it.
type Container struct {
	Name string
	Kind Kind

	restarts int32
	state    corev1.ContainerState
	last     corev1.ContainerState
}

// Label is its name, and what kind it is if not the usual one.
func (c Container) Label() string {
	return c.Name + [...]string{Main: "", Init: " (init)", Ephemeral: " (ephemeral)"}[c.Kind]
}

// started says whether there is a log: of the container that runs, or of the
// last one that did.
func (c Container) started() bool {
	return c.state.Running != nil || c.state.Terminated != nil || c.last.Terminated != nil
}

// says is what there is to know about the container, and whether that is bad,
// "" while it simply runs.
func (c Container) says() (text string, bad bool) {
	switch s := c.state; {
	case s.Running != nil:
		return "", false
	case s.Terminated != nil:
		text = c.Name + " has ended"
		if r := s.Terminated.Reason; r != "" && r != "Completed" && r != "Error" {
			text += " (" + r + ")"
		}
		return text + " with exit code " + strconv.Itoa(int(s.Terminated.ExitCode)), s.Terminated.ExitCode != 0
	case s.Waiting != nil:
		reason := cmp.Or(s.Waiting.Reason, "Waiting")
		text = c.Name + " is waiting to start: " + reason
		if m := s.Waiting.Message; m != "" {
			text += ". " + m
		}
		return text, reason != "ContainerCreating" && reason != "PodInitializing"
	}
	return c.Name + " has not started yet", false
}

// podState is what the watch says of the pod.
type podState struct {
	uid        string
	containers []Container
	// gone: there is none of that name.
	gone bool
}

// read takes in an object of the watch; false if that tells nothing.
func (p *podState) read(o backend.Object) bool {
	if o.Record == nil {
		if o.Status.State != realtime.StateLive || p.gone {
			return false
		}
		p.gone = true
		return true
	}
	var pod corev1.Pod
	if json.Unmarshal(o.Record.Object, &pod) != nil {
		return false // stored without its JSON
	}
	p.gone, p.uid, p.containers = false, string(pod.UID), nil
	add := func(kind Kind, name string, statuses []corev1.ContainerStatus) {
		c := Container{Name: name, Kind: kind}
		for _, s := range statuses {
			if s.Name == name {
				c.restarts, c.state, c.last = s.RestartCount, s.State, s.LastTerminationState
			}
		}
		p.containers = append(p.containers, c)
	}
	for _, c := range pod.Spec.Containers {
		add(Main, c.Name, pod.Status.ContainerStatuses)
	}
	for _, c := range pod.Spec.InitContainers {
		add(Init, c.Name, pod.Status.InitContainerStatuses)
	}
	for _, c := range pod.Spec.EphemeralContainers {
		add(Ephemeral, c.Name, pod.Status.EphemeralContainerStatuses)
	}
	return true
}

func (p *podState) container(name string) (Container, bool) {
	for _, c := range p.containers {
		if c.Name == name {
			return c, true
		}
	}
	return Container{}, false
}
