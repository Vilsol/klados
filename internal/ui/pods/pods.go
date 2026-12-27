// Package pods is what a watch says of a pod and its containers.
package pods

import (
	"cmp"
	"encoding/json"
	"strconv"

	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// defaultContainer is the annotation that kubectl goes by.
const defaultContainer = "kubectl.kubernetes.io/default-container"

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

	Restarts int32
	State    corev1.ContainerState
	// Last is how the one before the last restart ended.
	Last corev1.ContainerState
}

// Label is its name, and what kind it is if not the usual one.
func (c Container) Label() string {
	return c.Name + [...]string{Main: "", Init: " (init)", Ephemeral: " (ephemeral)"}[c.Kind]
}

// Started says whether there is a log: of the container that runs, or of the
// last one that did.
func (c Container) Started() bool {
	return c.State.Running != nil || c.State.Terminated != nil || c.Last.Terminated != nil
}

// Says is what there is to know about the container, and whether that is bad,
// "" while it simply runs.
func (c Container) Says() (text string, bad bool) {
	switch s := c.State; {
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

// Pod is what the watch says of the pod.
type Pod struct {
	UID        string
	Containers []Container
	// Default is the container that somebody who names none means: the first one, or
	// that of the annotation for this. "" while there are none.
	Default string
	// Gone: there is none of that name.
	Gone bool
	// Over is why nothing runs in it any more, "" while something may, and
	// Unscheduled why it has no node yet.
	Over, Unscheduled string
}

// Read takes in an object of the watch; false if that tells nothing.
func (p *Pod) Read(o backend.Object) bool {
	if o.Record == nil {
		if o.Status.State != realtime.StateLive || p.Gone {
			return false
		}
		p.Gone = true
		return true
	}
	var pod corev1.Pod
	if json.Unmarshal(o.Record.Object.JSON(), &pod) != nil {
		return false // stored without its JSON
	}
	p.Gone, p.UID, p.Containers = false, string(pod.UID), nil
	p.Over, p.Unscheduled = "", ""
	if phase := pod.Status.Phase; phase == corev1.PodFailed || phase == corev1.PodSucceeded {
		p.Over = cmp.Or(pod.Status.Message, pod.Status.Reason, string(phase))
	}
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			p.Unscheduled = cmp.Or(c.Message, c.Reason)
		}
	}
	add := func(kind Kind, name string, statuses []corev1.ContainerStatus) {
		if _, known := p.Container(name); known || name == "" {
			return // menus go by the name, and cannot have two
		}
		c := Container{Name: name, Kind: kind}
		for _, s := range statuses {
			if s.Name == name {
				c.Restarts, c.State, c.Last = s.RestartCount, s.State, s.LastTerminationState
			}
		}
		p.Containers = append(p.Containers, c)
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
	if p.Default = pod.Annotations[defaultContainer]; len(p.Containers) == 0 {
		p.Default = ""
	} else if _, there := p.Container(p.Default); !there {
		p.Default = p.Containers[0].Name
	}
	return true
}

// Container is the one of that name.
func (p *Pod) Container(name string) (Container, bool) {
	for _, c := range p.Containers {
		if c.Name == name {
			return c, true
		}
	}
	return Container{}, false
}
