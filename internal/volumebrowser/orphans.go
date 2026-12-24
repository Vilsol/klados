package volumebrowser

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster"
)

// ScanOrphans lists the pods of the cluster that a klados of the same user on the
// same host made (by their labels) and that are left over: of a session that is
// over, or, Unsure, of one that nothing is known of. The pods of the other
// klados that run now are none.
func ScanOrphans(ctx context.Context, conn *cluster.Connection, contextName string, sessions *sessions, hostLabel, userLabel string) ([]OrphanPod, error) {
	selector := fmt.Sprintf("%s in (%s,%s),%s=%s,%s=%s",
		LabelPurpose, PurposeValue, olderPurpose,
		LabelHost, hostLabel,
		LabelUser, userLabel,
	)
	list, err := conn.Dynamic.Resource(podGVR).Namespace("").List(ctx, metav1.ListOptions{
		LabelSelector: selector,
	})
	if err != nil {
		return nil, fmt.Errorf("listing pvc-browser pods: %w", err)
	}

	var orphans []OrphanPod
	for _, pod := range list.Items {
		labels := pod.GetLabels()
		session := labels[LabelSession]
		fate := sessions.of(session)
		if session == sessions.own || fate == alive {
			continue
		}
		orphans = append(orphans, OrphanPod{
			ContextName: contextName,
			Namespace:   pod.GetNamespace(),
			PodName:     pod.GetName(),
			PVCName:     claimName(&pod),
			CreatedAt:   creationTimestamp(&pod),
			SessionUUID: session,
			Unsure:      fate == unknown,
		})
	}
	return orphans, nil
}

func claimName(pod *unstructured.Unstructured) string {
	volumes, _, _ := unstructured.NestedSlice(pod.Object, "spec", "volumes")
	for _, v := range volumes {
		v, _ := v.(map[string]any)
		if name, _, _ := unstructured.NestedString(v, "persistentVolumeClaim", "claimName"); name != "" {
			return name
		}
	}
	return pod.GetLabels()[LabelPVC]
}

func creationTimestamp(pod *unstructured.Unstructured) time.Time {
	ts := pod.GetCreationTimestamp()
	return ts.Time
}
