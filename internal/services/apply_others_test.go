package services_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"gopkg.in/yaml.v3"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	dynfake "k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
)

// shared is a cluster in which others manage keys of the ConfigMaps.
type shared struct {
	*services.ResourceService
	t *testing.T
	// live are the objects by name, and managers who manages which of their keys.
	live     map[string]*unstructured.Unstructured
	managers map[string]map[string]string
	version  int
	// sent are the writes: "web force: {...}".
	sent []string
	// before runs ahead of each write.
	before func()
	kind   string
}

func newShared(t *testing.T, kind string) *shared {
	s := &shared{t: t, kind: kind, live: map[string]*unstructured.Unstructured{}, managers: map[string]map[string]string{}, before: func() {}}
	plural := strings.ToLower(kind) + "s"
	cs := kfake.NewSimpleClientset()
	cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: plural, Kind: kind, Namespaced: true}}}}
	dyn := dynfake.NewSimpleDynamicClient(scheme.Scheme)
	dyn.PrependReactor("get", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if o := s.live[a.(k8stesting.GetAction).GetName()]; o != nil {
			return true, o.DeepCopy(), nil
		}
		return true, nil, k8serrors.NewNotFound(schema.GroupResource{Resource: plural}, "x")
	})
	dyn.PrependReactor("patch", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		patch := a.(k8stesting.PatchActionImpl)
		dry := len(patch.PatchOptions.DryRun) > 0
		if !dry {
			s.before()
		}
		return s.apply(patch, dry)
	})
	reg, _ := resource.NewRegistry()
	enrichers := resource.NewEnricherRegistry()
	conn := &cluster.Connection{Clientset: cs, Dynamic: dyn, Discovery: cs.Discovery()}
	s.ResourceService = services.NewResourceServiceForApplyTest(cs, dyn, cs.Discovery(), resource.NewResourceEngine(&testConnProvider{conn: conn}, enrichers), reg, enrichers)
	return s
}

func (s *shared) apply(patch k8stesting.PatchActionImpl, dry bool) (bool, runtime.Object, error) {
	name := patch.GetName()
	want := &unstructured.Unstructured{}
	testza.AssertNoError(s.t, want.UnmarshalJSON(patch.GetPatch()))
	data, _, _ := unstructured.NestedStringMap(want.Object, "data")
	is, found := s.live[name]
	if uid := want.GetUID(); uid != "" && !found { // as the API server says it (patcher.applyPatch)
		return true, nil, k8serrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, name, fmt.Errorf("uid mismatch: the provided object specified uid %s, and no existing object was found", uid))
	}
	if !found {
		is = &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": s.kind}}
		is.SetName(name)
		is.SetUID("uid-1")
	}
	is = is.DeepCopy()
	now, _, _ := unstructured.NestedStringMap(is.Object, "data")
	if now == nil {
		now = map[string]string{}
	}
	var causes []metav1.StatusCause
	changed := !found
	for key, value := range data {
		if now[key] != value {
			changed = true
			if who := s.managers[name][key]; who != "" {
				causes = append(causes, metav1.StatusCause{Type: metav1.CauseTypeFieldManagerConflict, Message: fmt.Sprintf("conflict with %q using v1", who), Field: ".data." + key})
			}
		}
		now[key] = value
	}
	force := patch.PatchOptions.Force != nil && *patch.PatchOptions.Force
	if len(causes) > 0 && !force {
		err := k8serrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, name, fmt.Errorf("others"))
		err.ErrStatus.Details.Causes = causes
		return true, nil, err
	}
	if version := want.GetResourceVersion(); version != "" && version != is.GetResourceVersion() {
		return true, nil, k8serrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, name, fmt.Errorf("the object has been modified"))
	}
	testza.AssertNoError(s.t, unstructured.SetNestedStringMap(is.Object, now, "data"))
	if dry {
		return true, is, nil
	}
	s.sent = append(s.sent, name+map[bool]string{true: " taken"}[force])
	if changed {
		s.version++
		is.SetResourceVersion(fmt.Sprint(s.version))
	}
	for _, c := range causes {
		delete(s.managers[name], strings.TrimPrefix(c.Field, ".data."))
	}
	s.live[name] = is
	return true, is, nil
}

// has puts a value into a cluster, as of a manager.
func (s *shared) has(name, key, value, manager string) {
	o := s.live[name]
	if o == nil {
		o = &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": s.kind}}
		o.SetName(name)
		o.SetUID("uid-1")
		s.managers[name] = map[string]string{}
	}
	o = o.DeepCopy()
	testza.AssertNoError(s.t, unstructured.SetNestedField(o.Object, value, "data", key))
	s.version++
	o.SetResourceVersion(fmt.Sprint(s.version))
	s.live[name] = o
	s.managers[name][key] = manager
}

func (s *shared) value(name, key string) string {
	v, _, _ := unstructured.NestedString(s.live[name].Object, "data", key)
	return v
}

// object is one of the kind, as in "web size: '3', mode: fast".
func (s *shared) object(text string) map[string]any {
	name, data, _ := strings.Cut(text, " ")
	var obj map[string]any
	testza.AssertNoError(s.t, yaml.Unmarshal([]byte("{apiVersion: v1, kind: "+s.kind+", metadata: {name: "+name+", namespace: default}, data: {"+data+"}}"), &obj))
	return obj
}

func (s *shared) gvr() string { return "core.v1." + strings.ToLower(s.kind) + "s" }

// asked is the question about an object, of a trial.
func (s *shared) asked(text string) services.Trial {
	s.t.Helper()
	t, err := s.TryApply("ctx", s.gvr(), s.object(text))
	testza.AssertNoError(s.t, err)
	return t
}

func (s *shared) applied(text string, answer services.ManifestAnswer) error {
	s.t.Helper()
	obj, err := services.Without(s.gvr(), s.object(text), answer.Left)
	testza.AssertNoError(s.t, err)
	_, err = s.ApplyObject("ctx", s.gvr(), obj, answer)
	return err
}

func question(err error) string {
	if q, is := errors.AsType[*services.OthersError](err); is {
		return services.Others(q.Conflicts)
	}
	return fmt.Sprint(err)
}

func TestApplyObject_TakesOverOrLeavesOut(t *testing.T) {
	const web = "web size: '3', mode: slow, mine: x"
	for _, take := range []bool{true, false} {
		s := newShared(t, "ConfigMap")
		s.has("web", "size", "5", "hpa")
		s.has("web", "mode", "slow", "admin")
		testza.AssertEqual(t, "hpa: data.size", question(s.applied(web, services.ManifestAnswer{})))
		trial := s.asked(web)
		testza.AssertEqual(t, []services.FieldConflict{{Field: "data.size", Manager: "hpa", From: `"5"`, To: `"3"`}}, trial.Conflicts)
		testza.AssertLen(t, s.sent, 0)

		answer := services.ManifestAnswer{Left: []string{"data.size"}}
		if take {
			answer = services.ManifestAnswer{Ticket: trial.Ticket}
		}
		testza.AssertNoError(t, s.applied(web, answer))
		testza.AssertEqual(t, map[bool][]string{true: {"web taken"}, false: {"web"}}[take], s.sent)
		testza.AssertEqual(t, map[bool]string{true: "3", false: "5"}[take], s.value("web", "size"))
		testza.AssertEqual(t, "x", s.value("web", "mine"))
	}
}

// An answer is good for what the user saw: other values, fields or managers since
// are asked about again, and nothing is sent.
func TestApplyObject_AsksAgainForWhatChanged(t *testing.T) {
	const web = "web size: '3', mode: fast"
	for name, change := range map[string]func(s *shared){
		"value":   func(s *shared) { s.has("web", "size", "6", "hpa") },
		"field":   func(s *shared) { s.has("web", "mode", "slow", "admin") },
		"manager": func(s *shared) { s.has("web", "size", "5", "keda") },
	} {
		s := newShared(t, "ConfigMap")
		s.has("web", "size", "5", "hpa")
		ticket := s.asked(web).Ticket
		change(s)
		q, is := errors.AsType[*services.OthersError](s.applied(web, services.ManifestAnswer{Ticket: ticket}))
		testza.AssertTrue(t, is, name)
		testza.AssertLen(t, s.sent, 0, name)
		testza.AssertNoError(t, s.applied(web, services.ManifestAnswer{Ticket: q.Ticket}), name)
	}
	// What has nothing to do with the question is no reason to ask again.
	s := newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	ticket := s.asked("web size: '3'").Ticket
	s.has("web", "status", "busy", "controller")
	testza.AssertNoError(t, s.applied("web size: '3'", services.ManifestAnswer{Ticket: ticket}))
}

// Somebody changes the object between the last look at it and the write.
func TestApplyObject_ChangedWhileItIsSent(t *testing.T) {
	const web = "web size: '3', mode: fast"
	s := newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	ticket := s.asked(web).Ticket
	writes := 0
	once := func(change func()) func() {
		writes = 0
		return func() {
			if writes++; writes == 1 {
				change()
			}
		}
	}
	s.before = once(func() { s.has("web", "mode", "slow", "admin") })
	testza.AssertEqual(t, "admin: data.mode; hpa: data.size", question(s.applied(web, services.ManifestAnswer{Ticket: ticket})))
	testza.AssertLen(t, s.sent, 0)

	// A change of something else is waited out.
	ticket = s.asked(web).Ticket
	s.before = once(func() { s.has("web", "status", "busy", "controller") })
	testza.AssertNoError(t, s.applied(web, services.ManifestAnswer{Ticket: ticket}))
	testza.AssertEqual(t, "busy", s.value("web", "status"))
	testza.AssertEqual(t, 2, writes)

	// So is one by which the others gave the field up.
	s = newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	ticket = s.asked("web size: '3'").Ticket
	s.has("web", "size", "5", "")
	testza.AssertNoError(t, s.applied("web size: '3'", services.ManifestAnswer{Ticket: ticket}))
	testza.AssertEqual(t, []string{"web"}, s.sent)
}

// The object is deleted after the question. Without its fields it would be made, with
// the defaults of the cluster for them.
func TestApplyObject_DeletedSinceItWasAsked(t *testing.T) {
	const web = "web size: '3', mode: fast"
	for _, late := range []bool{false, true} {
		s := newShared(t, "ConfigMap")
		s.has("web", "size", "5", "hpa")
		ticket := s.asked(web).Ticket
		if remove := func() { delete(s.live, "web"); delete(s.managers, "web") }; late {
			s.before = remove // while it is sent
		} else {
			remove()
		}
		testza.AssertEqual(t, services.ErrGone, s.applied(web, services.ManifestAnswer{Left: []string{"data.size"}}))
		testza.AssertLen(t, s.sent, 0)

		// Taken over, it is made as it is in the text.
		s.before = func() {}
		testza.AssertNoError(t, s.applied(web, services.ManifestAnswer{Ticket: ticket}))
		testza.AssertEqual(t, "3", s.value("web", "size"))
	}
}

// The values of a Secret are in no question, and still count.
func TestApplyObject_SecretsAreNotShown(t *testing.T) {
	const web = "web password: aHVzaA=="
	s := newShared(t, "Secret")
	s.has("web", "password", "c2VjcmV0", "vault")
	first := s.asked(web)
	testza.AssertEqual(t, []services.FieldConflict{{Field: "data.password", Manager: "vault", Hidden: true}}, first.Conflicts)
	s.has("web", "password", "bmV3ZXI=", "vault")
	again, is := errors.AsType[*services.OthersError](s.applied(web, services.ManifestAnswer{Ticket: first.Ticket}))
	testza.AssertTrue(t, is)
	testza.AssertNotEqual(t, first.Ticket, again.Ticket)
}

func TestWithout_LeavesOutWhatIsThere(t *testing.T) {
	_, err := services.Without("core.v1.configmaps", newShared(t, "ConfigMap").object("web size: '3'"), []string{"data.other"})
	testza.AssertEqual(t, "data.other cannot be left out: the object has no field of that name, which may be that of another version of its kind. Remove what stands for it from the text, or take the field over", fmt.Sprint(err))
}

// Text of a Secret counts as what the API server makes of it.
func TestApplyObject_TextOfASecret(t *testing.T) {
	s := newShared(t, "Secret")
	s.has("web", "password", "c2VjcmV0", "vault")
	obj := s.object("web password: hush")
	obj["stringData"] = obj["data"]
	delete(obj, "data")
	trial, err := s.TryApply("ctx", s.gvr(), obj)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "vault: data.password", services.Others(trial.Conflicts))
	_, err = s.ApplyObject("ctx", s.gvr(), obj, services.ManifestAnswer{Ticket: trial.Ticket})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "aHVzaA==", s.value("web", "password"))
}

// A kind is found in any version that is served, also in one that its group does not
// prefer.
func TestFindKind(t *testing.T) {
	s := newShared(t, "ConfigMap")
	for name, want := range map[string]string{
		"v1 ConfigMap": "core.v1.configmaps true", "v1 Nothing": " false", "example.org/v1 ConfigMap": " false",
	} {
		apiVersion, kind, _ := strings.Cut(name, " ")
		gvr, namespaced, err := s.FindKind("ctx", apiVersion, kind)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want, fmt.Sprint(gvr, " ", namespaced), name)
	}
}
