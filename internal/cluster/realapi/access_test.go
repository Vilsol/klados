//go:build realapi && linux

package realapi_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	flowcontrolv1 "k8s.io/api/flowcontrol/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
)

// allow lets the limited user do verbs to resources in ns, as the administrator.
func (a *app) allow(ns string, resources []string, verbs ...string) {
	a.t.Helper()
	made, err := a.kube.RbacV1().Roles(ns).Create(a.ctx, &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{GenerateName: "r-"}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Resources: resources, Verbs: verbs}}}, metav1.CreateOptions{})
	must(a.t, err)
	_, err = a.kube.RbacV1().RoleBindings(ns).Create(a.ctx, &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{GenerateName: "r-"},
		RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: made.Name}, Subjects: []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "User", Name: realapi.Limited}}}, metav1.CreateOptions{})
	must(a.t, err)
}

// A list that was forbidden is there when it is opened after the user was let in.
func TestAccessGrantedMeanwhile(t *testing.T) {
	a := connected(t, realapi.Limited)
	ns := a.namespace()
	open := func() (realtime.View, func()) {
		v, release, err := a.Realtime.Views.Acquire(a.ctx, realtime.Query{Scope: realtime.Scope{Context: a.id, GVR: pods, Namespaces: []string{ns}}})
		must(t, err)
		return v, release
	}
	v, release := open()
	// Until klados has made something of it, the message is the API server's.
	a.eventually("the refusal", func() bool {
		s := v.Status()
		return s.State == realtime.StateForbidden && strings.Contains(s.Message, "No permission")
	})
	release()
	a.allow(ns, []string{"pods"}, "list", "watch")
	a.eventually("the list", func() bool {
		v, release := open()
		defer release()
		time.Sleep(200 * time.Millisecond) // a user is no faster
		return v.Status().State == realtime.StateLive
	})

	_, err := a.Resource.GetResourceRaw(a.id, "core.v1.secrets", ns, "x")
	testza.AssertTrue(t, apierrors.IsForbidden(err))
}

func TestUnknownUser(t *testing.T) {
	a := klados(t, shared, realapi.Nobody)
	a.eventually("the problem", func() bool {
		for _, c := range a.App.ClusterManager().ListContexts() {
			if string(c.ID) == a.id && c.Problem != nil {
				return c.Problem.Kind == cluster.ProblemUnauthorized
			}
		}
		return false
	})
}

// A load plan's steps and metadata requests are what the API server takes.
func TestMetadataFirst(t *testing.T) {
	a := connected(t, realapi.Admin)
	withWidgets(a)
	ns := a.namespace()
	on := true
	must(t, a.config.Update(func(c *config.Config) { c.Realtime.Loading.MetadataFirst = &on }))
	a.eventually("the plan", func() bool { return a.Realtime.Plans.Plan(a.id, deployments).First != nil })
	for name, kind := range map[string]corev1.SecretType{"plain": corev1.SecretTypeOpaque, "sh.helm.release.v1.a.v1": "helm.sh/release.v1"} {
		_, err := a.kube.CoreV1().Secrets(ns).Create(a.ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name}, Type: kind, Data: map[string][]byte{"a": []byte("b"), "c": []byte("d")}}, metav1.CreateOptions{})
		must(t, err)
	}
	a.put("shop.example.com.v1.widgets", ns, "apiVersion: shop.example.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {colour: red}\n")
	a.put(deployments, ns, web)
	cell := func(gvr, name, id string) func() string {
		v := a.view(realtime.Query{Scope: realtime.Scope{GVR: gvr, Namespaces: []string{ns}}})
		return func() string {
			if r := rows(v)[name]; r != nil {
				if c, ok := r.Cell(id); ok && !c.IsState() {
					s, _ := c.FacetValue()
					return s
				}
			}
			return ""
		}
	}
	for _, c := range []struct{ gvr, name, id, want string }{
		{"core.v1.secrets", "plain", "Keys", "2"},
		{"core.v1.secrets", "sh.helm.release.v1.a.v1", "Keys", "1"},
		{"core.v1.secrets", "sh.helm.release.v1.a.v1", "Type", "helm.sh/release.v1"},
		{"shop.example.com.v1.widgets", "w", "Colour", "red"},
		{deployments, "web", "Ready", "0/2"},
	} {
		got := cell(c.gvr, c.name, c.id)
		last := ""
		a.eventually(c.gvr+" "+c.id, func() bool {
			if s := got(); s != last {
				last = s
				t.Log(c.gvr, c.name, c.id, s)
			}
			return last == c.want
		})
	}
	a.put("shop.example.com.v1.widgets", ns, "apiVersion: shop.example.com/v1\nkind: Widget\nmetadata: {name: later}\nspec: {colour: blue}\n")
	later := cell("shop.example.com.v1.widgets", "later", "Colour")
	a.eventually("one that is made later", func() bool { return later() == "blue" })
}

// An API server that is too busy for the user (429) is there, and what he asked
// for comes once it has room again.
func TestTooManyRequests(t *testing.T) {
	a := connected(t, realapi.Limited)
	ns := a.namespace()
	a.allow(ns, []string{"configmaps"}, "*")
	none, flows := int32(0), a.kube.FlowcontrolV1()
	_, err := flows.PriorityLevelConfigurations().Create(a.ctx, &flowcontrolv1.PriorityLevelConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "nothing"}, Spec: flowcontrolv1.PriorityLevelConfigurationSpec{
		Type: flowcontrolv1.PriorityLevelEnablementLimited, Limited: &flowcontrolv1.LimitedPriorityLevelConfiguration{NominalConcurrencyShares: &none, BorrowingLimitPercent: &none, LimitResponse: flowcontrolv1.LimitResponse{Type: flowcontrolv1.LimitResponseTypeReject}}}}, metav1.CreateOptions{})
	must(t, err)
	_, err = flows.FlowSchemas().Create(a.ctx, &flowcontrolv1.FlowSchema{ObjectMeta: metav1.ObjectMeta{Name: "nothing"}, Spec: flowcontrolv1.FlowSchemaSpec{
		PriorityLevelConfiguration: flowcontrolv1.PriorityLevelConfigurationReference{Name: "nothing"}, MatchingPrecedence: 2,
		Rules: []flowcontrolv1.PolicyRulesWithSubjects{{Subjects: []flowcontrolv1.Subject{{Kind: flowcontrolv1.SubjectKindUser, User: &flowcontrolv1.UserSubject{Name: realapi.Limited}}},
			ResourceRules:    []flowcontrolv1.ResourcePolicyRule{{Verbs: []string{"*"}, APIGroups: []string{"*"}, Resources: []string{"*"}, ClusterScope: true, Namespaces: []string{"*"}}},
			NonResourceRules: []flowcontrolv1.NonResourcePolicyRule{{Verbs: []string{"*"}, NonResourceURLs: []string{"*"}}}}}}}, metav1.CreateOptions{})
	must(t, err)
	room := func() {
		_ = flows.FlowSchemas().Delete(context.Background(), "nothing", deleteNow)
		_ = flows.PriorityLevelConfigurations().Delete(context.Background(), "nothing", deleteNow)
	}
	t.Cleanup(room)
	// One request at a time is let through all the same: others take its place.
	others, enough := context.WithCancel(a.ctx)
	t.Cleanup(enough)
	client, err := rest.HTTPClientFor(shared.Config(realapi.Limited))
	must(t, err)
	var refused atomic.Int32
	for range 20 {
		go func() {
			for others.Err() == nil {
				req, _ := http.NewRequestWithContext(others, http.MethodGet, shared.URL()+"/api/v1/namespaces/"+ns+"/configmaps", nil)
				if res, err := client.Do(req); err == nil {
					_, _ = io.Copy(io.Discard, res.Body)
					_ = res.Body.Close()
					if res.StatusCode == http.StatusTooManyRequests {
						refused.Add(1)
					}
				}
			}
		}()
	}
	a.eventually("the API server to refuse", func() bool { return refused.Load() > 100 })

	v := a.view(realtime.Query{Scope: realtime.Scope{GVR: "core.v1.configmaps", Namespaces: []string{ns}}})
	start := time.Now()
	last := v.Status()
	for time.Since(start) < 3*time.Second {
		if s := v.Status(); s.State != last.State || s.Message != last.Message {
			t.Logf("%s: %+v", time.Since(start), s)
			last = s
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, p := a.state()
	t.Logf("%v %+v", s, p)
	start = time.Now()
	_, err = a.Resource.GetResourceRaw(a.id, "core.v1.configmaps", ns, "x")
	t.Logf("a read after %s: %v", time.Since(start), err)
	t.Logf("refused %d", refused.Load())
	enough()
	room()
	a.eventually("the list", func() bool { return v.Status().State == realtime.StateLive })
}
