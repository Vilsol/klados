package portforward

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
)

const resolveTimeout = 15 * time.Second

// target is the pod a forward should tunnel to right now.
type target struct {
	pod  string
	port int
	// stable: the pod is a StatefulSet member and keeps its name when recreated.
	stable bool
}

// targetGoneError: the specific pod a forward pointed at no longer exists.
type targetGoneError struct{ msg string }

func (e *targetGoneError) Error() string { return e.msg }

// permanentError: retrying cannot help until the user changes the forward.
type permanentError struct{ msg string }

func (e *permanentError) Error() string { return e.msg }

// resolveTarget is the discovery layer: it picks the pod and pod port for a
// forward. Any error that is not a targetGoneError or permanentError is
// transient and retried with backoff.
func resolveTarget(ctx context.Context, conn *cluster.Connection, spec ForwardSpec) (target, error) {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()

	switch spec.TargetKind {
	case TargetKindPod, TargetKindStatefulPod:
		return resolveNamedPod(ctx, conn, spec)
	case TargetKindSelector:
		gvr, err := realtime.ParseGVR(spec.TargetGVR)
		if err != nil {
			return target{}, &permanentError{err.Error()}
		}
		if gvr.Group == "" && gvr.Resource == "services" {
			return resolveService(ctx, conn, spec)
		}
		return resolveWorkload(ctx, conn, gvr, spec)
	default:
		return target{}, &permanentError{fmt.Sprintf("unknown target kind %q", spec.TargetKind)}
	}
}

func resolveNamedPod(ctx context.Context, conn *cluster.Connection, spec ForwardSpec) (target, error) {
	stable := spec.TargetKind == TargetKindStatefulPod
	pod, err := conn.Clientset.CoreV1().Pods(spec.Namespace).Get(ctx, spec.TargetName, metav1.GetOptions{})
	if err != nil {
		if !noSuchPod(err) {
			return target{}, fmt.Errorf("getting pod %s: %w", spec.TargetName, err)
		}
		if stable {
			return target{}, fmt.Errorf("waiting for pod %s to be recreated", spec.TargetName)
		}
		return target{}, &targetGoneError{fmt.Sprintf("pod %s no longer exists", spec.TargetName)}
	}
	if !stable {
		stable = controlledByStatefulSet(pod)
	}
	if reason := unusable(pod); reason != "" {
		if stable {
			return target{}, fmt.Errorf("waiting for pod %s: %s", pod.Name, reason)
		}
		return target{}, &targetGoneError{fmt.Sprintf("pod %s %s", pod.Name, reason)}
	}
	return target{pod: pod.Name, port: spec.RemotePort, stable: stable}, nil
}

// noSuchPod: the API server says that there is no such pod, and not something in
// front of it that there is no such page.
func noSuchPod(err error) bool {
	var said apierrors.APIStatus
	if !apierrors.IsNotFound(err) || !errors.As(err, &said) {
		return false
	}
	d := said.Status().Details
	return d != nil && d.Kind == "pods" && !slices.ContainsFunc(d.Causes, func(c metav1.StatusCause) bool {
		return c.Type == metav1.CauseTypeUnexpectedServerResponse
	})
}

// podGone asks whether the cluster has no such pod, or one that ended and that
// nothing starts again under its name. It is false while that is not known, and
// for a pod that is being deleted, which may be to replace it.
func podGone(ctx context.Context, conn *cluster.Connection, namespace, name string) bool {
	pod, err := conn.Clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return noSuchPod(err)
	}
	return hasEnded(pod) && !controlledByStatefulSet(pod)
}

func hasEnded(pod *corev1.Pod) bool {
	return pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
}

// classifyPodTarget reports whether a pod keeps its name across restarts,
// following its controller owner reference.
func classifyPodTarget(ctx context.Context, conn *cluster.Connection, namespace, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	pod, err := conn.Clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, fmt.Errorf("pod %s not found in namespace %s", name, namespace)
	}
	if err != nil {
		return false, nil
	}
	return controlledByStatefulSet(pod), nil
}

func controlledByStatefulSet(pod *corev1.Pod) bool {
	ref := metav1.GetControllerOf(pod)
	return ref != nil && ref.Kind == "StatefulSet"
}

func unusable(pod *corev1.Pod) string {
	if pod.DeletionTimestamp != nil {
		return "is terminating"
	}
	if hasEnded(pod) {
		return fmt.Sprintf("has terminated (%s)", pod.Status.Phase)
	}
	return ""
}

func resolveService(ctx context.Context, conn *cluster.Connection, spec ForwardSpec) (target, error) {
	svc, err := conn.Clientset.CoreV1().Services(spec.Namespace).Get(ctx, spec.TargetName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return target{}, fmt.Errorf("service %s not found", spec.TargetName)
		}
		return target{}, fmt.Errorf("getting service %s: %w", spec.TargetName, err)
	}
	if len(svc.Spec.Selector) == 0 {
		return target{}, &permanentError{fmt.Sprintf("service %s has no pod selector", svc.Name)}
	}
	pods, err := listPods(ctx, conn, spec.Namespace, labels.SelectorFromSet(svc.Spec.Selector))
	if err != nil {
		return target{}, err
	}
	pod := selectBestPod(pods)
	if pod == nil {
		return target{}, fmt.Errorf("no running pods for service %s", svc.Name)
	}
	port, err := servicePodPort(svc, pod, spec.RemotePort)
	if err != nil {
		return target{}, err
	}
	return target{pod: pod.Name, port: port}, nil
}

// servicePodPort maps a Service port to the port on the chosen pod, like
// `kubectl port-forward svc/...`: the ServicePort's targetPort, resolving a
// named targetPort against the pod's container ports. A port that matches no
// ServicePort is used on the pod as-is.
func servicePodPort(svc *corev1.Service, pod *corev1.Pod, servicePort int) (int, error) {
	for _, sp := range svc.Spec.Ports {
		if int(sp.Port) != servicePort || (sp.Protocol != "" && sp.Protocol != corev1.ProtocolTCP) {
			continue
		}
		if sp.TargetPort.Type == intstr.String {
			for _, c := range pod.Spec.Containers {
				for _, cp := range c.Ports {
					if cp.Name == sp.TargetPort.StrVal {
						return int(cp.ContainerPort), nil
					}
				}
			}
			return 0, fmt.Errorf("pod %s has no container port named %q", pod.Name, sp.TargetPort.StrVal)
		}
		if sp.TargetPort.IntValue() == 0 {
			return int(sp.Port), nil
		}
		return sp.TargetPort.IntValue(), nil
	}
	return servicePort, nil
}

// resolveWorkload picks the best pod of a workload, preferring pods whose
// controller chain leads back to the workload and falling back to plain
// selector matches for workloads that do not set owner references.
func resolveWorkload(ctx context.Context, conn *cluster.Connection, gvr schema.GroupVersionResource, spec ForwardSpec) (target, error) {
	obj, err := conn.Dynamic.Resource(gvr).Namespace(spec.Namespace).Get(ctx, spec.TargetName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return target{}, fmt.Errorf("%s %s not found", gvr.Resource, spec.TargetName)
		}
		return target{}, fmt.Errorf("getting %s %s: %w", gvr.Resource, spec.TargetName, err)
	}
	sel, err := workloadSelector(obj)
	if err != nil {
		return target{}, &permanentError{fmt.Sprintf("%s %s: %v", gvr.Resource, spec.TargetName, err)}
	}
	pods, err := listPods(ctx, conn, spec.Namespace, sel)
	if err != nil {
		return target{}, err
	}
	if owned := ownedPods(ctx, conn, spec.Namespace, obj.GetUID(), pods); len(owned) > 0 {
		pods = owned
	}
	pod := selectBestPod(pods)
	if pod == nil {
		return target{}, fmt.Errorf("no running pods for %s %s", gvr.Resource, spec.TargetName)
	}
	return target{pod: pod.Name, port: spec.RemotePort, stable: controlledByStatefulSet(pod)}, nil
}

func workloadSelector(obj *unstructured.Unstructured) (labels.Selector, error) {
	raw, found, _ := unstructured.NestedMap(obj.Object, "spec", "selector")
	if !found || len(raw) == 0 {
		return nil, fmt.Errorf("no pod selector")
	}
	_, hasLabels := raw["matchLabels"]
	_, hasExprs := raw["matchExpressions"]
	if !hasLabels && !hasExprs {
		set := labels.Set{}
		for k, v := range raw {
			if s, ok := v.(string); ok {
				set[k] = s
			}
		}
		if len(set) == 0 {
			return nil, fmt.Errorf("no pod selector")
		}
		return labels.SelectorFromSet(set), nil
	}
	var ls metav1.LabelSelector
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &ls); err != nil {
		return nil, fmt.Errorf("invalid selector: %w", err)
	}
	sel, err := metav1.LabelSelectorAsSelector(&ls)
	if err != nil {
		return nil, fmt.Errorf("invalid selector: %w", err)
	}
	if sel.Empty() {
		return nil, fmt.Errorf("no pod selector")
	}
	return sel, nil
}

// ownedPods keeps the pods controlled by uid directly or through a
// ReplicaSet (Deployment → ReplicaSet → Pod).
func ownedPods(ctx context.Context, conn *cluster.Connection, namespace string, uid types.UID, pods []corev1.Pod) []corev1.Pod {
	rsOwner := map[string]types.UID{}
	var out []corev1.Pod
	for _, pod := range pods {
		ref := metav1.GetControllerOf(&pod)
		if ref == nil {
			continue
		}
		if ref.UID == uid {
			out = append(out, pod)
			continue
		}
		if ref.Kind != "ReplicaSet" {
			continue
		}
		owner, ok := rsOwner[ref.Name]
		if !ok {
			if rs, err := conn.Clientset.AppsV1().ReplicaSets(namespace).Get(ctx, ref.Name, metav1.GetOptions{}); err == nil {
				if rsRef := metav1.GetControllerOf(rs); rsRef != nil {
					owner = rsRef.UID
				}
			}
			rsOwner[ref.Name] = owner
		}
		if owner == uid {
			out = append(out, pod)
		}
	}
	return out
}

func listPods(ctx context.Context, conn *cluster.Connection, namespace string, sel labels.Selector) ([]corev1.Pod, error) {
	list, err := conn.Clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: sel.String()})
	if err != nil {
		return nil, fmt.Errorf("listing pods: %w", err)
	}
	return list.Items, nil
}

// selectBestPod picks Running over not running, then Ready over not ready,
// then the newest. Terminating and terminated pods are never picked.
func selectBestPod(pods []corev1.Pod) *corev1.Pod {
	var candidates []*corev1.Pod
	for i := range pods {
		if unusable(&pods[i]) == "" {
			candidates = append(candidates, &pods[i])
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		ar, br := a.Status.Phase == corev1.PodRunning, b.Status.Phase == corev1.PodRunning
		if ar != br {
			return ar
		}
		if ra, rb := podReady(a), podReady(b); ra != rb {
			return ra
		}
		return a.CreationTimestamp.After(b.CreationTimestamp.Time)
	})
	return candidates[0]
}

func podReady(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
