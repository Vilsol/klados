package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	errors "k8s.io/apimachinery/pkg/api/errors"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	appsv1client "k8s.io/client-go/kubernetes/typed/apps/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
)

type ResourceService struct {
	appService  *AppService
	drainSvc    *DrainService
	engine      *resource.ResourceEngine
	registry    *resource.Registry
	enricherReg *resource.EnricherRegistry
	templateReg *resource.TemplateRegistry
	ctx         context.Context
}

func NewResourceService(appSvc *AppService, drainSvc *DrainService) *ResourceService {
	return &ResourceService{appService: appSvc, drainSvc: drainSvc}
}

func NewResourceServiceWithRegistry(reg *resource.TemplateRegistry) *ResourceService {
	return &ResourceService{templateReg: reg}
}

func (s *ResourceService) Startup(ctx context.Context) error {
	s.ctx = ctx

	reg, err := resource.NewRegistry()
	if err != nil {
		return err
	}

	enricherReg := resource.NewEnricherRegistry()
	if err := resource.RegisterBuiltin(reg, enricherReg, s.drainSvc); err != nil {
		return err
	}

	s.registry = reg
	s.enricherReg = enricherReg
	s.engine = resource.NewResourceEngine(s.appService.ClusterManager(), enricherReg)

	templateReg := resource.NewTemplateRegistry()
	if err := resource.LoadBuiltinTemplates(templateReg); err != nil {
		return fmt.Errorf("load builtin templates: %w", err)
	}
	s.templateReg = templateReg
	return nil
}

// For is the service with ctx as the context of its calls to clusters: what
// ends ctx ends them, and its marks (cluster.Request) are theirs.
func (s *ResourceService) For(ctx context.Context) *ResourceService {
	c := *s
	c.ctx = ctx
	return &c
}

// write runs fn, which changes the context's cluster, through
// AppService.Serve; fn gets the service whose calls may write.
func (s *ResourceService) write(ref, action string, fn func(s *ResourceService, id string) error) error {
	return s.appService.Serve(s.ctx, cluster.Request{Context: ref, Write: action}, func(ctx context.Context, id string) error {
		return fn(s.For(ctx), id)
	})
}

// writeObject is write with a result.
func writeObject[T any](s *ResourceService, ref, action string, fn func(s *ResourceService, id string) (T, error)) (T, error) {
	return Ask(s.ctx, s.appService, cluster.Request{Context: ref, Write: action}, func(ctx context.Context, id string) (T, error) {
		return fn(s.For(ctx), id)
	})
}

func (s *ResourceService) Shutdown() error {
	return nil
}

type ListResult struct {
	Items           []map[string]any `json:"items"`
	ResourceVersion string           `json:"resourceVersion"`
}

func (s *ResourceService) ListResources(contextName, gvr, namespace string) ([]map[string]any, error) {
	namespace = s.sanitizeNamespace(contextName, gvr, namespace)
	items, _, err := s.engine.List(s.ctx, contextName, gvr, namespace)
	return items, err
}

// ListResourcesWithVersion returns list items along with the list's ResourceVersion.
func (s *ResourceService) ListResourcesWithVersion(contextName, gvr, namespace string) (*ListResult, error) {
	namespace = s.sanitizeNamespace(contextName, gvr, namespace)
	items, rv, err := s.engine.List(s.ctx, contextName, gvr, namespace)
	if err != nil {
		return nil, err
	}
	return &ListResult{Items: items, ResourceVersion: rv}, nil
}

func (s *ResourceService) GetResource(contextName, gvr, namespace, name string) (map[string]any, error) {
	namespace = s.sanitizeNamespace(contextName, gvr, namespace)
	return s.engine.Get(s.ctx, contextName, gvr, namespace, name)
}

// GetResourceRaw is the object as the API server has it, with no enricher or
// plugin fields: what an editor shows and a full replace sends back.
func (s *ResourceService) GetResourceRaw(contextName, gvr, namespace, name string) (map[string]any, error) {
	namespace = s.sanitizeNamespace(contextName, gvr, namespace)
	return s.engine.GetRaw(s.ctx, contextName, gvr, namespace, name)
}

func (s *ResourceService) DeleteResource(contextName, gvr, namespace, name string) error {
	return s.write(contextName, "deleting a resource", func(s *ResourceService, id string) error {
		return s.engine.Delete(s.ctx, id, gvr, s.sanitizeNamespace(id, gvr, namespace), name)
	})
}

// sanitizeNamespace strips the namespace for cluster-scoped resources to prevent
// the dynamic client from hitting invalid namespaced API paths.
func (s *ResourceService) sanitizeNamespace(contextName, gvr, namespace string) string {
	if namespace == "" {
		return ""
	}
	if s.registry != nil {
		if desc, ok := s.registry.Get(gvr); ok && desc.ClusterScoped {
			return ""
		}
	}
	if s.appService != nil && s.appService.ClusterManager().ClusterScoped(contextName, gvr) {
		return ""
	}
	return namespace
}

func (s *ResourceService) ListAPIResources(contextName string) ([]cluster.APIResource, error) {
	discovered, err := s.appService.ClusterManager().Resources(contextName)
	if err != nil && len(discovered) == 0 {
		return nil, err
	}
	if err != nil {
		slox.Warn(s.ctx, "using partial discovery results", "context", contextName, "error", err)
	}
	return discovered, nil
}

func (s *ResourceService) GetDescriptors() []*resource.Descriptor {
	return s.registry.List()
}

func (s *ResourceService) Registry() *resource.Registry {
	return s.registry
}

func (s *ResourceService) EnricherRegistry() *resource.EnricherRegistry {
	return s.enricherReg
}

func (s *ResourceService) Engine() *resource.ResourceEngine {
	return s.engine
}

//wails:ignore
func (s *ResourceService) TemplateRegistry() *resource.TemplateRegistry {
	return s.templateReg
}

func (s *ResourceService) CreateResource(contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	return writeObject(s, contextName, "creating a resource", func(s *ResourceService, id string) (map[string]any, error) {
		return s.engine.Create(s.ctx, id, gvr, s.sanitizeNamespace(id, gvr, namespace), obj)
	})
}

func (s *ResourceService) UpdateResource(contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	return writeObject(s, contextName, "updating a resource", func(s *ResourceService, id string) (map[string]any, error) {
		return s.engine.Update(s.ctx, id, gvr, s.sanitizeNamespace(id, gvr, namespace), obj)
	})
}

func (s *ResourceService) UpdateResourceRaw(contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	return writeObject(s, contextName, "saving YAML", func(s *ResourceService, id string) (map[string]any, error) {
		return s.engine.UpdateRaw(s.ctx, id, gvr, s.sanitizeNamespace(id, gvr, namespace), obj)
	})
}

func (s *ResourceService) ForceDeleteResource(contextName, gvr, namespace, name string) error {
	return s.write(contextName, "force-deleting a resource", func(s *ResourceService, id string) error {
		return s.engine.ForceDelete(s.ctx, id, gvr, s.sanitizeNamespace(id, gvr, namespace), name)
	})
}

func (s *ResourceService) ScaleResource(contextName, gvr, namespace, name string, replicas int32) error {
	return s.write(contextName, "scaling", func(s *ResourceService, id string) error {
		return s.scale(id, gvr, namespace, name, replicas)
	})
}

func (s *ResourceService) scale(contextName, gvr, namespace, name string, replicas int32) error {
	var mgr *cluster.Manager
	if s.appService != nil {
		mgr = s.appService.ClusterManager()
	}
	if mgr != nil && mgr.HasScaleSubresource(contextName, gvr) {
		err := s.engine.Scale(s.ctx, contextName, gvr, namespace, name, replicas)
		if err == nil {
			return nil
		}
		if !errors.IsNotFound(err) && !errors.IsMethodNotSupported(err) {
			return err
		}
		// 404 / 405 → subresource unexpectedly absent; fall through to MergePatch.
	}
	return s.engine.ScaleViaMergePatch(s.ctx, contextName, gvr, namespace, name, replicas)
}

func (s *ResourceService) ExpandPVC(contextName, namespace, name, newSize string) error {
	return s.write(contextName, "expanding a volume claim", func(s *ResourceService, id string) error {
		return s.expandPVC(id, namespace, name, newSize)
	})
}

func (s *ResourceService) expandPVC(contextName, namespace, name, newSize string) error {
	obj, err := s.engine.Get(s.ctx, contextName, "core.v1.persistentvolumeclaims", namespace, name)
	if err != nil {
		return err
	}

	if err := canExpand(obj, name, newSize); err != nil {
		return err
	}

	patch := fmt.Sprintf(`{"spec":{"resources":{"requests":{"storage":%q}}}}`, newSize)
	_, err = s.engine.Patch(s.ctx, contextName, "core.v1.persistentvolumeclaims", namespace, name, types.MergePatchType, []byte(patch))
	return err
}

// canExpand says why a volume claim cannot get a new size.
func canExpand(obj map[string]any, name, newSize string) error {
	phase, _, _ := unstructured.NestedString(obj, "status", "phase")
	if phase != "Bound" {
		return fmt.Errorf("PVC %s is not Bound (phase: %s)", name, phase)
	}

	currentSizeStr, _, _ := unstructured.NestedString(obj, "status", "capacity", "storage")
	if currentSizeStr == "" {
		currentSizeStr, _, _ = unstructured.NestedString(obj, "spec", "resources", "requests", "storage")
	}

	currentQty, err := apiresource.ParseQuantity(currentSizeStr)
	if err != nil {
		return fmt.Errorf("failed to parse current size %q: %w", currentSizeStr, err)
	}

	newQty, err := apiresource.ParseQuantity(newSize)
	if err != nil {
		return fmt.Errorf("invalid size %q: %w", newSize, err)
	}

	if newQty.Cmp(currentQty) <= 0 {
		return fmt.Errorf("new size %s must be larger than current size %s", newSize, currentSizeStr)
	}
	return nil
}

func (s *ResourceService) RestartResource(contextName, gvr, namespace, name string) error {
	return s.write(contextName, "restarting", func(s *ResourceService, id string) error {
		ts := time.Now().UTC().Format(time.RFC3339)
		patch := []byte(fmt.Sprintf(
			`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`,
			ts,
		))
		_, err := s.engine.Patch(s.ctx, id, gvr, namespace, name, types.MergePatchType, patch)
		return err
	})
}

func (s *ResourceService) PauseRollout(contextName, namespace, name string) error {
	return s.write(contextName, "pausing a rollout", func(s *ResourceService, id string) error {
		_, err := s.engine.Patch(s.ctx, id, "apps.v1.deployments", namespace, name, types.MergePatchType, []byte(`{"spec":{"paused":true}}`))
		return err
	})
}

func (s *ResourceService) ResumeRollout(contextName, namespace, name string) error {
	return s.write(contextName, "resuming a rollout", func(s *ResourceService, id string) error {
		_, err := s.engine.Patch(s.ctx, id, "apps.v1.deployments", namespace, name, types.MergePatchType, []byte(`{"spec":{"paused":false}}`))
		return err
	})
}

type RolloutRevision struct {
	Revision int64          `json:"revision"`
	Name     string         `json:"name"`
	Labels   map[string]any `json:"labels,omitempty"`
	Created  time.Time      `json:"created"`
	// Images are those of the containers.
	Images []string `json:"images,omitempty"`
}

func imagesOf(template corev1.PodTemplateSpec) (out []string) {
	for _, c := range template.Spec.Containers {
		out = append(out, c.Image)
	}
	return out
}

// selectedBy lists what a workload's selector matches, as the revisions of the
// workload do, and not the thousands of others that a namespace can have.
func selectedBy(selector *metav1.LabelSelector) metav1.ListOptions {
	selects, err := metav1.LabelSelectorAsSelector(selector)
	if selector == nil || err != nil {
		return metav1.ListOptions{} // whose they are is checked in any case
	}
	return metav1.ListOptions{LabelSelector: selects.String()}
}

func (s *ResourceService) GetRolloutHistory(contextName, gvr, namespace, name string) ([]RolloutRevision, error) {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return nil, err
	}

	apps := conn.Clientset.AppsV1()
	switch gvr {
	case "apps.v1.deployments":
		deploy, err := apps.Deployments(namespace).Get(s.ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		rsList, err := apps.ReplicaSets(namespace).List(s.ctx, selectedBy(deploy.Spec.Selector))
		if err != nil {
			return nil, err
		}
		var revisions []RolloutRevision
		for _, rs := range rsList.Items {
			for _, ref := range rs.OwnerReferences {
				if ref.UID == deploy.UID {
					revStr := rs.Annotations["deployment.kubernetes.io/revision"]
					rev, _ := strconv.ParseInt(revStr, 10, 64)
					revisions = append(revisions, RolloutRevision{
						Revision: rev,
						Name:     rs.Name,
						Created:  rs.CreationTimestamp.Time,
						Images:   imagesOf(rs.Spec.Template),
					})
					break
				}
			}
		}
		return revisions, nil

	case "apps.v1.statefulsets", "apps.v1.daemonsets":
		var owner types.UID
		var selector *metav1.LabelSelector
		if gvr == "apps.v1.statefulsets" {
			sts, err := apps.StatefulSets(namespace).Get(s.ctx, name, metav1.GetOptions{})
			if err != nil {
				return nil, err
			}
			owner, selector = sts.UID, sts.Spec.Selector
		} else {
			ds, err := apps.DaemonSets(namespace).Get(s.ctx, name, metav1.GetOptions{})
			if err != nil {
				return nil, err
			}
			owner, selector = ds.UID, ds.Spec.Selector
		}
		crList, err := apps.ControllerRevisions(namespace).List(s.ctx, selectedBy(selector))
		if err != nil {
			return nil, err
		}
		var revisions []RolloutRevision
		for _, cr := range crList.Items {
			for _, ref := range cr.OwnerReferences {
				if ref.UID == owner {
					var data struct {
						Spec struct {
							Template corev1.PodTemplateSpec `json:"template"`
						} `json:"spec"`
					}
					_ = json.Unmarshal(cr.Data.Raw, &data) // without it there are no images to tell
					revisions = append(revisions, RolloutRevision{
						Revision: cr.Revision,
						Name:     cr.Name,
						Created:  cr.CreationTimestamp.Time,
						Images:   imagesOf(data.Spec.Template),
					})
					break
				}
			}
		}
		return revisions, nil
	}

	return nil, fmt.Errorf("rollback not supported for %s", gvr)
}

// rollbackPreservedAnnotations are kept from the Deployment rather than taken
// from the target ReplicaSet, as kubectl rollout undo does.
var rollbackPreservedAnnotations = map[string]bool{
	corev1.LastAppliedConfigAnnotation:          true,
	"deployment.kubernetes.io/revision":         true,
	"deployment.kubernetes.io/revision-history": true,
	"deployment.kubernetes.io/desired-replicas": true,
	"deployment.kubernetes.io/max-replicas":     true,
	appsv1.DeprecatedRollbackTo:                 true,
}

func (s *ResourceService) RollbackToRevision(contextName, gvr, namespace, name string, revision int64) error {
	return s.write(contextName, "rolling back", func(s *ResourceService, id string) error {
		return s.rollbackToRevision(id, gvr, namespace, name, "", revision)
	})
}

// rollbackToRevision patches the object that it read, by its UID: that with uid,
// or, for "", whichever has the name.
func (s *ResourceService) rollbackToRevision(contextName, gvr, namespace, name string, uid types.UID, revision int64) error {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return err
	}
	apps := conn.Clientset.AppsV1()

	switch gvr {
	case "apps.v1.deployments":
		return s.rollbackDeployment(apps, namespace, name, uid, revision)

	case "apps.v1.statefulsets":
		sts, err := apps.StatefulSets(namespace).Get(s.ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := sameObject(sts, uid); err != nil {
			return err
		}
		patch, err := s.controllerRevisionData(apps, namespace, sts.UID, sts.Spec.Selector, revision)
		if err != nil {
			return err
		}
		_, err = apps.StatefulSets(namespace).Patch(s.ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		return err

	case "apps.v1.daemonsets":
		ds, err := apps.DaemonSets(namespace).Get(s.ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := sameObject(ds, uid); err != nil {
			return err
		}
		patch, err := s.controllerRevisionData(apps, namespace, ds.UID, ds.Spec.Selector, revision)
		if err != nil {
			return err
		}
		_, err = apps.DaemonSets(namespace).Patch(s.ctx, name, types.StrategicMergePatchType, patch, metav1.PatchOptions{})
		return err
	}

	return fmt.Errorf("rollback not supported for %s", gvr)
}

// rollbackDeployment replaces the pod template with the target ReplicaSet's
// (minus pod-template-hash) and takes its annotations, as kubectl rollout undo
// does. A strategic merge would keep anything added since that revision.
func (s *ResourceService) rollbackDeployment(apps appsv1client.AppsV1Interface, namespace, name string, uid types.UID, revision int64) error {
	deploy, err := apps.Deployments(namespace).Get(s.ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if err := sameObject(deploy, uid); err != nil {
		return err
	}
	if deploy.Spec.Paused {
		return fmt.Errorf("cannot roll back a paused deployment; resume it first")
	}

	rsList, err := apps.ReplicaSets(namespace).List(s.ctx, selectedBy(deploy.Spec.Selector))
	if err != nil {
		return err
	}
	var owned []*appsv1.ReplicaSet
	var revs []int64
	for i := range rsList.Items {
		rs := &rsList.Items[i]
		if !ownedBy(rs.OwnerReferences, deploy.UID) {
			continue
		}
		rev, err := strconv.ParseInt(rs.Annotations["deployment.kubernetes.io/revision"], 10, 64)
		if err != nil {
			continue
		}
		owned = append(owned, rs)
		revs = append(revs, rev)
	}
	idx := pickRevision(revs, revision)
	if idx < 0 {
		return revisionNotFound(revision)
	}
	target := owned[idx]

	template := target.Spec.Template.DeepCopy()
	delete(template.Labels, appsv1.DefaultDeploymentUniqueLabelKey)

	annotations := map[string]string{}
	for k := range rollbackPreservedAnnotations {
		if v, ok := deploy.Annotations[k]; ok {
			annotations[k] = v
		}
	}
	for k, v := range target.Annotations {
		if !rollbackPreservedAnnotations[k] {
			annotations[k] = v
		}
	}

	patch, err := json.Marshal([]map[string]any{
		{"op": "replace", "path": "/spec/template", "value": template},
		{"op": "add", "path": "/metadata/annotations", "value": annotations},
		{"op": "add", "path": "/metadata/uid", "value": deploy.UID},
	})
	if err != nil {
		return err
	}
	_, err = apps.Deployments(namespace).Patch(s.ctx, name, types.JSONPatchType, patch, metav1.PatchOptions{})
	return err
}

// controllerRevisionData returns the strategic merge patch stored in the
// owner's ControllerRevision, for the owner alone. Its template carries
// "$patch": "replace", which only a strategic merge patch honours.
func (s *ResourceService) controllerRevisionData(apps appsv1client.AppsV1Interface, namespace string, owner types.UID, selector *metav1.LabelSelector, revision int64) ([]byte, error) {
	crList, err := apps.ControllerRevisions(namespace).List(s.ctx, selectedBy(selector))
	if err != nil {
		return nil, err
	}
	var owned []*appsv1.ControllerRevision
	var revs []int64
	for i := range crList.Items {
		cr := &crList.Items[i]
		if ownedBy(cr.OwnerReferences, owner) {
			owned = append(owned, cr)
			revs = append(revs, cr.Revision)
		}
	}
	idx := pickRevision(revs, revision)
	if idx < 0 {
		return nil, revisionNotFound(revision)
	}
	var patch map[string]any
	if err := json.Unmarshal(owned[idx].Data.Raw, &patch); err != nil {
		return nil, err
	}
	patch["metadata"] = map[string]any{"uid": owner}
	return json.Marshal(patch)
}

func ownedBy(refs []metav1.OwnerReference, uid types.UID) bool {
	for _, ref := range refs {
		if ref.UID == uid {
			return true
		}
	}
	return false
}

// pickRevision returns the index of want in revs, or for want == 0 the
// second-highest revision (the one before the current), or -1.
func pickRevision(revs []int64, want int64) int {
	if want != 0 {
		return slices.Index(revs, want)
	}
	latest, previous := -1, -1
	for i, r := range revs {
		switch {
		case latest < 0 || r > revs[latest]:
			previous, latest = latest, i
		case previous < 0 || r > revs[previous]:
			previous = i
		}
	}
	return previous
}

func revisionNotFound(revision int64) error {
	if revision == 0 {
		return fmt.Errorf("no previous revision to roll back to")
	}
	return fmt.Errorf("revision %d not found", revision)
}

func (s *ResourceService) DeleteJobCascade(contextName, namespace, name string) error {
	return s.write(contextName, "deleting a job", func(s *ResourceService, id string) error {
		conn, err := s.appService.ClusterManager().GetConnection(id)
		if err != nil {
			return err
		}
		policy := metav1.DeletePropagationForeground
		return conn.Clientset.BatchV1().Jobs(namespace).Delete(s.ctx, name, metav1.DeleteOptions{
			PropagationPolicy: &policy,
		})
	})
}

func (s *ResourceService) DeleteJobOrphan(contextName, namespace, name string) error {
	return s.write(contextName, "deleting a job", func(s *ResourceService, id string) error {
		conn, err := s.appService.ClusterManager().GetConnection(id)
		if err != nil {
			return err
		}
		policy := metav1.DeletePropagationOrphan
		return conn.Clientset.BatchV1().Jobs(namespace).Delete(s.ctx, name, metav1.DeleteOptions{
			PropagationPolicy: &policy,
		})
	})
}

func (s *ResourceService) TriggerCronJob(contextName, namespace, name string) error {
	return s.write(contextName, "triggering a cron job", func(s *ResourceService, id string) error {
		return s.triggerCronJob(id, namespace, name, "")
	})
}

func (s *ResourceService) triggerCronJob(contextName, namespace, name string, uid types.UID) error {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return err
	}
	cj, err := conn.Clientset.BatchV1().CronJobs(namespace).Get(s.ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if err := sameObject(cj, uid); err != nil {
		return err
	}
	ts := time.Now().Unix() // so that of a double click the second is refused
	suffix := fmt.Sprintf("-manual-%d", ts)
	maxPrefix := 63 - len(suffix)
	prefix := name
	if len(prefix) > maxPrefix {
		prefix = strings.TrimRight(prefix[:maxPrefix], "-.")
	}
	jobName := prefix + suffix

	annotations := map[string]string{"cronjob.kubernetes.io/instantiate": "manual"}
	maps.Copy(annotations, cj.Spec.JobTemplate.Annotations)
	controller := true
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:        jobName,
			Namespace:   namespace,
			Annotations: annotations,
			Labels:      cj.Spec.JobTemplate.Labels,
			// As kubectl create job --from has it: BlockOwnerDeletion, which
			// NewControllerRef sets, takes a permission more.
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: batchv1.SchemeGroupVersion.String(), Kind: "CronJob",
				Name: cj.Name, UID: cj.UID, Controller: &controller,
			}},
		},
		Spec: cj.Spec.JobTemplate.Spec,
	}
	job.Spec.Selector = nil
	delete(job.Spec.Template.Labels, "batch.kubernetes.io/controller-uid")
	delete(job.Spec.Template.Labels, "batch.kubernetes.io/job-name")

	_, err = conn.Clientset.BatchV1().Jobs(namespace).Create(s.ctx, job, metav1.CreateOptions{})
	return err
}

func (s *ResourceService) SuspendCronJob(contextName, namespace, name string) error {
	return s.write(contextName, "suspending a cron job", func(s *ResourceService, id string) error {
		suspendTrue := true
		patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"suspend": suspendTrue}})
		_, err := s.engine.Patch(s.ctx, id, "batch.v1.cronjobs", namespace, name, types.MergePatchType, patch)
		return err
	})
}

func (s *ResourceService) ResumeCronJob(contextName, namespace, name string) error {
	return s.write(contextName, "resuming a cron job", func(s *ResourceService, id string) error {
		suspendFalse := false
		patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"suspend": suspendFalse}})
		_, err := s.engine.Patch(s.ctx, id, "batch.v1.cronjobs", namespace, name, types.MergePatchType, patch)
		return err
	})
}

func (s *ResourceService) GetTemplates(contextName, gvr string) ([]resource.Template, error) {
	templates := s.templateReg.GetTemplates(gvr)
	if len(templates) > 0 {
		return templates, nil
	}
	if s.appService != nil {
		if t, ok := s.schemaTemplate(contextName, gvr); ok {
			return []resource.Template{t}, nil
		}
	}
	return []resource.Template{bareSkeletonTemplate(gvr)}, nil
}

// schemaTemplate is an empty object of a kind that the cluster serves.
func (s *ResourceService) schemaTemplate(contextName, gvr string) (resource.Template, bool) {
	resources, err := s.appService.ClusterManager().Resources(contextName)
	at := slices.IndexFunc(resources, func(r cluster.APIResource) bool { return r.GVR == gvr })
	if at < 0 {
		slox.Debug(s.ctx, "template for a kind that was not discovered", "gvr", gvr, "error", err)
		t, err := resource.SchemaTemplate(gvr, "", true)
		return t, err == nil
	}
	kind := resources[at].Kind
	spec := true
	if schema, err := NewSchemaService(s.appService).For(s.ctx).GetSchema(contextName, gvr, kind); err == nil {
		if properties, ok := schema["properties"].(map[string]any); ok {
			_, spec = properties["spec"]
		}
	}
	t, err := resource.SchemaTemplate(gvr, kind, spec)
	return t, err == nil
}

func (s *ResourceService) GetAllTemplateGVRs(contextName string) ([]string, error) {
	seen := make(map[string]struct{})
	for _, gvr := range s.templateReg.GetAllGVRs() {
		seen[gvr] = struct{}{}
	}
	if s.appService != nil {
		resources, err := s.appService.ClusterManager().Resources(contextName)
		if err != nil {
			slox.Warn(s.ctx, "using partial discovery results", "context", contextName, "error", err)
		}
		for _, r := range resources {
			seen[r.GVR] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for gvr := range seen {
		out = append(out, gvr)
	}
	sort.Strings(out)
	return out, nil
}

func bareSkeletonTemplate(gvr string) resource.Template {
	return resource.Template{
		GVR:     gvr,
		Name:    "Default",
		Content: "apiVersion: \"\"\nkind: \"\"\nmetadata:\n  name: \"\"\nspec: {}\n",
		Source:  "schema",
	}
}

const applyingManifest = "applying a manifest"

func (s *ResourceService) ApplyManifest(contextName, yamlContent string) ([]resource.ApplyResult, error) {
	return writeObject(s, contextName, applyingManifest, func(s *ResourceService, id string) ([]resource.ApplyResult, error) {
		return s.applyManifest(id, yamlContent)
	})
}

func (s *ResourceService) applyManifest(contextName, yamlContent string) ([]resource.ApplyResult, error) {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return nil, err
	}
	kinds := kindResolver{disc: conn.Discovery, known: map[string]*metav1.APIResourceList{}}

	decoder := yaml.NewDecoder(strings.NewReader(yamlContent))
	var results []resource.ApplyResult

	for {
		var doc yaml.Node
		var raw map[string]any
		err := decoder.Decode(&doc)
		if err == nil {
			asKubernetesReads(&doc)
			err = doc.Decode(&raw)
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			results = append(results, resource.ApplyResult{Error: fmt.Sprintf("decode YAML: %v", err)})
			if _, ok := err.(*yaml.TypeError); ok {
				continue
			}
			break
		}
		if len(raw) == 0 {
			continue
		}

		apiVersion, _, _ := unstructured.NestedString(raw, "apiVersion")
		kind, _, _ := unstructured.NestedString(raw, "kind")
		if apiVersion == "" || kind == "" {
			results = append(results, resource.ApplyResult{Error: "missing apiVersion or kind"})
			continue
		}

		obj := &unstructured.Unstructured{Object: raw}
		gvr, namespaced, err := kinds.resolve(apiVersion, kind)
		if err == nil && namespaced && obj.GetNamespace() == "" {
			err = fmt.Errorf("%s %s has no metadata.namespace", kind, obj.GetName())
		}
		if err != nil {
			results = append(results, resource.ApplyResult{GVR: gvr, Name: obj.GetName(), Error: err.Error()})
			continue
		}
		if !namespaced {
			unstructured.RemoveNestedField(raw, "metadata", "namespace")
		}

		// Read-only may have been turned on since the last object.
		if refused := s.appService.CheckWritable(contextName, applyingManifest); refused != nil {
			results = append(results, resource.ApplyResult{GVR: gvr, Error: refused.Error()})
			continue
		}

		result, applyErr := s.engine.Apply(s.ctx, contextName, gvr, obj)
		if applyErr != nil {
			results = append(results, resource.ApplyResult{GVR: gvr, Error: applyErr.Error()})
			continue
		}
		results = append(results, *result)
	}

	return results, nil
}

// asKubernetesReads makes strings of what YAML has other types for and JSON
// has not: dates, and the names of fields.
func asKubernetesReads(n *yaml.Node) {
	if n.ShortTag() == "!!timestamp" {
		n.Tag = "!!str"
	}
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && child.Kind == yaml.ScalarNode && child.ShortTag() != "!!merge" {
			child.Tag = "!!str"
			continue
		}
		asKubernetesReads(child)
	}
}

// kindResolver finds the resources of kinds in any version that is served, not
// only in the preferred one, and asks for each version once.
type kindResolver struct {
	disc  discovery.DiscoveryInterface
	known map[string]*metav1.APIResourceList
}

func (k kindResolver) resolve(apiVersion, kind string) (gvr string, namespaced bool, err error) {
	list := k.known[apiVersion]
	if list == nil {
		if list, err = k.disc.ServerResourcesForGroupVersion(apiVersion); err != nil && !errors.IsNotFound(err) {
			return "", false, fmt.Errorf("reading the kinds of %s: %w", apiVersion, err)
		}
	}
	if list != nil {
		for _, r := range list.APIResources {
			if r.Kind == kind && !strings.Contains(r.Name, "/") {
				k.known[apiVersion] = list
				gvr, err := resource.GVRStringFromAPIResource(apiVersion, r.Name)
				return gvr, r.Namespaced, err
			}
		}
	}
	return "", false, fmt.Errorf("no resource found for kind %q (apiVersion: %q)", kind, apiVersion)
}

func nestedString(obj map[string]any, path ...string) (string, bool, error) {
	cur := any(obj)
	for _, k := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false, nil
		}
		cur = m[k]
	}
	s, ok := cur.(string)
	return s, ok, nil
}
