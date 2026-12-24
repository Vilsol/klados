package services_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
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

func (s *shared) text(objects ...string) string {
	var docs []string
	for _, o := range objects {
		name, data, _ := strings.Cut(o, " ")
		docs = append(docs, "apiVersion: v1\nkind: "+s.kind+"\nmetadata: {name: "+name+", namespace: default}\ndata: {"+data+"}\n")
	}
	return strings.Join(docs, "---\n")
}

func (s *shared) apply1(text string, answers ...services.ManifestAnswer) (services.ManifestResult, []string) {
	s.t.Helper()
	r, err := s.ApplyManifest("ctx", text, answers...)
	testza.AssertNoError(s.t, err)
	return r, said(r)
}

func said(r services.ManifestResult) (out []string) {
	for _, o := range r.Objects {
		says := o.Action + o.Error + o.Untried
		if o.OthersError != nil {
			says += services.Others(o.Conflicts)
		}
		out = append(out, fmt.Sprintf("%d %s %s", o.Object, o.Name, says))
	}
	return out
}

// One object with fields of others holds all of a text back until the user said
// what to do. Then each is sent once.
func TestApplyManifest_AsksFirst(t *testing.T) {
	for _, take := range []bool{true, false} {
		s := newShared(t, "ConfigMap")
		s.has("web", "size", "5", "hpa")
		s.has("web", "mode", "slow", "admin")
		text := s.text("new a: b", "web size: '3', mode: slow, mine: x")
		r, says := s.apply1(text)
		testza.AssertFalse(t, r.Sent)
		testza.AssertEqual(t, []string{"0 new created", "1 web hpa: data.size"}, says)
		testza.AssertEqual(t, []services.FieldConflict{{Field: "data.size", Manager: "hpa", From: `"5"`, To: `"3"`}}, r.Objects[1].Conflicts)
		testza.AssertLen(t, s.sent, 0)

		answer := services.ManifestAnswer{Object: 1, Left: []string{"data.size"}}
		if take {
			answer = services.ManifestAnswer{Object: 1, Ticket: r.Objects[1].Ticket}
		}
		r, says = s.apply1(text, answer)
		testza.AssertTrue(t, r.Sent)
		testza.AssertEqual(t, []string{"0 new created", "1 web configured"}, says)
		testza.AssertEqual(t, map[bool][]string{true: {"new", "web taken"}, false: {"new", "web"}}[take], s.sent)
		testza.AssertEqual(t, map[bool]string{true: "3", false: "5"}[take], s.value("web", "size"))
		testza.AssertEqual(t, "x", s.value("web", "mine"))
		if take {
			_, says = s.apply1(text)
			testza.AssertEqual(t, []string{"0 new unchanged", "1 web unchanged"}, says)
		}
	}
}

// An answer is good for what the user saw: other values, fields or managers since
// are asked about again, and nothing is sent.
func TestApplyManifest_AsksAgainForWhatChanged(t *testing.T) {
	for name, change := range map[string]func(s *shared){
		"value":   func(s *shared) { s.has("web", "size", "6", "hpa") },
		"field":   func(s *shared) { s.has("web", "mode", "slow", "admin") },
		"manager": func(s *shared) { s.has("web", "size", "5", "keda") },
	} {
		s := newShared(t, "ConfigMap")
		s.has("web", "size", "5", "hpa")
		text := s.text("web size: '3', mode: fast")
		r, _ := s.apply1(text)
		change(s)
		again, _ := s.apply1(text, services.ManifestAnswer{Ticket: r.Objects[0].Ticket})
		testza.AssertFalse(t, again.Sent, name)
		testza.AssertNotNil(t, again.Objects[0].OthersError, name)
		testza.AssertLen(t, s.sent, 0, name)
		again, _ = s.apply1(text, services.ManifestAnswer{Ticket: again.Objects[0].Ticket})
		testza.AssertEqual(t, "configured", again.Objects[0].Action, name)
	}
	// What has nothing to do with the question is no reason to ask again.
	s := newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	r, _ := s.apply1(s.text("web size: '3'"))
	s.has("web", "status", "busy", "controller")
	_, says := s.apply1(s.text("web size: '3'"), services.ManifestAnswer{Ticket: r.Objects[0].Ticket})
	testza.AssertEqual(t, []string{"0 web configured"}, says)
}

// Somebody changes the object between the last look at it and the write.
func TestApplyManifest_ChangedWhileItIsSent(t *testing.T) {
	s := newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	text := s.text("first a: b", "web size: '3', mode: fast")
	r, _ := s.apply1(text)
	writes := 0
	s.before = func() {
		if writes++; writes == 2 { // "first", then "web"
			s.has("web", "mode", "slow", "admin")
		}
	}
	r, says := s.apply1(text, services.ManifestAnswer{Object: 1, Ticket: r.Objects[1].Ticket})
	testza.AssertTrue(t, r.Sent)
	testza.AssertEqual(t, []string{"0 first created", "1 web admin: data.mode; hpa: data.size"}, says)
	testza.AssertEqual(t, []string{"first"}, s.sent)

	// What was sent is not sent again.
	_, says = s.apply1(text, services.ManifestAnswer{Done: true}, services.ManifestAnswer{Object: 1, Left: []string{"data.mode", "data.size"}})
	testza.AssertEqual(t, []string{"1 web unchanged"}, says)
	testza.AssertEqual(t, []string{"first", "web"}, s.sent)

	// A change of something else is waited out.
	r, _ = s.apply1(text, services.ManifestAnswer{Done: true})
	writes = 0
	s.before = func() {
		if writes++; writes == 1 {
			s.has("web", "status", "busy", "controller")
		}
	}
	_, says = s.apply1(text, services.ManifestAnswer{Done: true}, services.ManifestAnswer{Object: 1, Ticket: r.Objects[0].Ticket})
	testza.AssertEqual(t, []string{"1 web configured"}, says)
	testza.AssertEqual(t, "busy", s.value("web", "status"))
	testza.AssertEqual(t, 2, writes)

	// So is one by which the others gave the field up.
	s = newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	text = s.text("web size: '3'")
	r, _ = s.apply1(text)
	s.has("web", "size", "5", "")
	_, says = s.apply1(text, services.ManifestAnswer{Ticket: r.Objects[0].Ticket})
	testza.AssertEqual(t, []string{"0 web configured"}, says)
	testza.AssertEqual(t, []string{"web"}, s.sent)
}

// The object is deleted after the question. Without its fields it would be made, with
// the defaults of the cluster for them.
func TestApplyManifest_DeletedSinceItWasAsked(t *testing.T) {
	const gone = "web it was deleted since klados asked, and is not made again without the fields that were left out; apply it again to make it with all of them"
	for _, late := range []bool{false, true} {
		s := newShared(t, "ConfigMap")
		s.has("web", "size", "5", "hpa")
		text := s.text("web size: '3', mode: fast", "other a: b")
		r, _ := s.apply1(text)
		if remove := func() { delete(s.live, "web"); delete(s.managers, "web") }; late {
			s.before = remove // while it is sent
		} else {
			remove()
		}
		answer := services.ManifestAnswer{Left: []string{"data.size"}}
		_, says := s.apply1(text, answer)
		testza.AssertEqual(t, []string{"0 " + gone, "1 other created"}, says)
		testza.AssertEqual(t, []string{"other"}, s.sent)

		// Taken over, it is made as it is in the text.
		s.before = func() {}
		_, says = s.apply1(text, services.ManifestAnswer{Ticket: r.Objects[0].Ticket})
		testza.AssertEqual(t, []string{"0 web created", "1 other unchanged"}, says)
		testza.AssertEqual(t, "3", s.value("web", "size"))
	}
}

// The values of a Secret are in no question, and still count.
func TestApplyManifest_SecretsAreNotShown(t *testing.T) {
	s := newShared(t, "Secret")
	s.has("web", "password", "c2VjcmV0", "vault")
	text := s.text("web password: aHVzaA==")
	r, _ := s.apply1(text)
	testza.AssertEqual(t, []services.FieldConflict{{Field: "data.password", Manager: "vault", Hidden: true}}, r.Objects[0].Conflicts)
	s.has("web", "password", "bmV3ZXI=", "vault")
	again, _ := s.apply1(text, services.ManifestAnswer{Ticket: r.Objects[0].Ticket})
	testza.AssertFalse(t, again.Sent)
	testza.AssertNotEqual(t, r.Objects[0].Ticket, again.Objects[0].Ticket)
}

func TestApplyManifest_LeavesOutWhatIsThere(t *testing.T) {
	s := newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	_, says := s.apply1(s.text("web size: '3'"), services.ManifestAnswer{Left: []string{"data.other"}})
	testza.AssertEqual(t, []string{"0 web data.other cannot be left out: the object has no field of that name, which may be that of another version of its kind. Remove what stands for it from the text, or take the field over"}, says)
	testza.AssertLen(t, s.sent, 0)
}

func TestTryManifest(t *testing.T) {
	s := newShared(t, "ConfigMap")
	s.has("web", "size", "5", "hpa")
	s.has("same", "a", "b", "")
	r, err := s.TryManifest("ctx", s.text("web size: '3'", "same a: b", "same a: c", "new a: b")+"---\nkind: Nothing\n")
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, r.Sent)
	testza.AssertEqual(t, []string{"0 web hpa: data.size", "1 same unchanged", "2 same configured", "3 new created", "4  missing apiVersion or kind"}, said(r))
	testza.AssertLen(t, slices.Concat(s.sent), 0)
}

// Text of a Secret counts as what the API server makes of it.
func TestApplyManifest_TextOfASecret(t *testing.T) {
	s := newShared(t, "Secret")
	s.has("web", "password", "c2VjcmV0", "vault")
	text := strings.Replace(s.text("web password: hush"), "\ndata:", "\nstringData:", 1)
	r, says := s.apply1(text)
	testza.AssertEqual(t, []string{"0 web vault: data.password"}, says)
	s.apply1(text, services.ManifestAnswer{Ticket: r.Objects[0].Ticket})
	testza.AssertEqual(t, "aHVzaA==", s.value("web", "password"))
}
