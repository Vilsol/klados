package cluster

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

func rule(verbs, resources string, names ...string) authv1.ResourceRule {
	return authv1.ResourceRule{Verbs: strings.Fields(verbs), APIGroups: []string{"", "apps"}, Resources: strings.Fields(resources), ResourceNames: names}
}

type rightsFixture struct {
	linkFixture
	api *synthetic.Cluster

	mu    sync.Mutex
	asked []string // the reviews
	// hold, if set, is read before a review is answered.
	hold chan struct{}
}

func (f *rightsFixture) reviews() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

func (f *rightsFixture) told() int { return len(f.log.on("cluster:" + f.id + ":permissions")) }

func (f *rightsFixture) may(verb, gvr, sub, ns, name string) Verdict {
	return f.m.May(context.Background(), f.id, Access{Verb: verb, GVR: gvr, Subresource: sub, Namespace: ns, Name: name})
}

// restricted is a cluster whose user is under rules, and which knows its kinds.
func restricted(t *testing.T, rules *synthetic.Rules) *rightsFixture {
	t.Helper()
	f := &rightsFixture{api: synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3, synthetic.GVRNodes: 1}, Namespaces: 3, History: 64})}
	f.api.Restrict(rules)
	next := f.api.Handler()
	f.linkFixture = connectThrough(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, which, ok := strings.Cut(r.URL.Path, "/authorization.k8s.io/v1/self"); ok {
			f.mu.Lock()
			f.asked = append(f.asked, which)
			hold := f.hold
			f.mu.Unlock()
			if hold != nil {
				<-hold
			}
		}
		next.ServeHTTP(w, r)
	}), "{}", nil)
	f.await(t, StatusConnected)
	_, err := f.m.DiscoverResources(f.id)
	testza.AssertNoError(t, err)
	return f
}

func TestMay(t *testing.T) {
	const pods, deployments, nodes, namespaces = "core.v1.pods", "apps.v1.deployments", "core.v1.nodes", "core.v1.namespaces"
	rules := synthetic.Rules{
		Everywhere: []authv1.ResourceRule{rule("get list watch", "pods nodes namespaces"), rule("patch", "nodes")},
		In: map[string][]authv1.ResourceRule{
			"ns-000": {rule("delete", "pods"), rule("create", "pods/exec"), rule("patch", "*/scale"), rule("update", "deployments", "mine"), rule("create", "deployments", "useless"), rule("delete", "namespaces")},
			"ns-001": {rule("*", "*")},
		},
	}
	cases := []struct {
		verb, gvr, sub, ns, name string
		want                     Verdict
		// webhook is the answer where the rules prove nothing, if it is another.
		webhook *Verdict
	}{
		{"get", pods, "", "ns-002", "p", Yes, nil},
		{"delete", pods, "", "ns-000", "p", Yes, nil},
		{"delete", pods, "", "ns-002", "p", No, nil},
		{"delete", pods, "", "ns-001", "p", Yes, nil},
		{"create", pods, "exec", "ns-000", "p", Yes, nil},
		{"create", pods, "portforward", "ns-000", "p", No, nil},
		{"get", pods, "log", "ns-000", "p", No, nil}, // "pods" is not "pods/log"
		{"patch", deployments, "scale", "ns-000", "web", Yes, nil},
		{"patch", deployments, "", "ns-000", "web", No, nil},
		{"update", deployments, "", "ns-000", "mine", Yes, nil},
		{"update", deployments, "", "ns-000", "theirs", No, nil},
		{"update", deployments, "", "ns-000", "", NotKnown, nil}, // one of them
		{"delete", deployments, "", "ns-000", "", No, new(NotKnown)},
		{"create", deployments, "", "ns-000", "mine", No, nil}, // nobody may create by name
		{"create", deployments, "", "ns-001", "", Yes, nil},
		{"patch", nodes, "", "", "n", Yes, nil},
		{"patch", nodes, "", "stray", "n", Yes, nil},
		{"delete", nodes, "", "", "n", No, nil},
		{"delete", namespaces, "", "", "ns-000", Yes, nil}, // a Role in it is enough
		{"delete", namespaces, "", "", "ns-002", No, nil},
		{"create", namespaces, "", "", "new", No, nil},
		{"delete", pods, "", "", "", NotKnown, nil}, // some namespace allows it
		{"delete", "core.v1.unheard-of", "", "", "x", NotKnown, nil},
		{"delete", "nonsense", "", "ns-000", "x", NotKnown, nil},
	}
	for _, webhook := range []bool{false, true} {
		rules.Webhook = webhook
		f := restricted(t, &rules)
		for _, c := range cases {
			want := c.want
			if webhook && c.webhook != nil {
				want = *c.webhook
			}
			testza.AssertEqual(t, want, f.may(c.verb, c.gvr, c.sub, c.ns, c.name), fmt.Sprint("webhook: ", webhook, " ", c.verb, " ", c.gvr, "/", c.sub, " ", c.ns, "/", c.name))
		}
	}

	f := restricted(t, &synthetic.Rules{NoReviews: true})
	testza.AssertEqual(t, NotKnown, f.may("delete", pods, "", "ns-000", "p"), "a server that does not say")
	testza.AssertEqual(t, NotKnown, f.m.May(context.Background(), "nobody", Access{Verb: "get", GVR: pods, Namespace: "ns-000"}))
	f.outage.Refuse()
	testza.AssertNotNil(t, f.listPods(context.Background()))
	f.await(t, StatusError)
	testza.AssertEqual(t, NotKnown, f.may("get", pods, "", "ns-002", "p"), "a cluster that is down")
}

// The rules leave out what an authorizer without rules allows, such as that of
// system:masters, and what came since they were read: a "no" is the API server's.
func TestMay_ANoIsNeverOfTheRulesAlone(t *testing.T) {
	f := restricted(t, &synthetic.Rules{Everywhere: []authv1.ResourceRule{rule("get", "pods")}})
	testza.AssertEqual(t, Yes, f.may("get", "core.v1.pods", "", "ns-000", "p"))
	f.api.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{rule("get delete", "pods")}})
	testza.AssertEqual(t, Yes, f.may("delete", "core.v1.pods", "", "ns-000", "p"))
	testza.AssertEqual(t, No, f.may("patch", "core.v1.pods", "", "ns-000", "p"))
	testza.AssertEqual(t, 3, f.reviews(), "one for each action that the rules do not name")
}

// One request tells all that is allowed in a namespace, and only those that somebody
// opened something in are asked for.
func TestMay_AsksOncePerNamespace(t *testing.T) {
	f := restricted(t, &synthetic.Rules{Everywhere: []authv1.ResourceRule{rule("get delete patch update", "pods")}})
	testza.AssertEqual(t, 0, f.reviews(), "nothing before anybody asks")
	var wg sync.WaitGroup
	for _, verb := range []string{"delete", "patch", "update", "get"} {
		for i := range 20 {
			wg.Go(func() { f.may(verb, "core.v1.pods", "", "ns-000", fmt.Sprint(i)) })
		}
	}
	wg.Wait()
	testza.AssertEqual(t, 1, f.reviews())
	f.may("delete", "core.v1.pods", "", "ns-001", "x")
	testza.AssertEqual(t, 2, f.reviews())

	conn, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	for i := range maxRights + 50 {
		conn.rights.learn(rightsQuestion{Namespace: fmt.Sprint(i)}, rightsAnswer{verdict: Yes})
	}
	testza.AssertLen(t, conn.rights.known, maxRights)
}

// With something beside RBAC the action itself is asked about: of every object
// first, and only then of this one.
func TestMay_ReviewsOfAWebhook(t *testing.T) {
	f := restricted(t, &synthetic.Rules{Webhook: true, Everywhere: []authv1.ResourceRule{rule("delete", "pods"), rule("patch", "pods", "mine")}})
	for i := range 5 {
		testza.AssertEqual(t, Yes, f.may("delete", "core.v1.pods", "", "ns-000", fmt.Sprint(i)))
	}
	testza.AssertEqual(t, 2, f.reviews(), "the rules, and one for all objects")
	testza.AssertEqual(t, Yes, f.may("patch", "core.v1.pods", "", "ns-000", "mine"))
	testza.AssertEqual(t, No, f.may("patch", "core.v1.pods", "", "ns-000", "theirs"))
	testza.AssertEqual(t, 5, f.reviews())
}

// What was found out is dropped when the API server refuses something, and when
// the cluster is back.
func TestMay_IsAskedAnew(t *testing.T) {
	all := &synthetic.Rules{Everywhere: []authv1.ResourceRule{rule("*", "*")}}
	none := &synthetic.Rules{Everywhere: []authv1.ResourceRule{rule("get list watch", "*")}}
	f := restricted(t, all)
	mayDelete := func() Verdict { return f.may("delete", "core.v1.pods", "", "ns-000", "pod-0000000") }
	testza.AssertEqual(t, Yes, mayDelete())
	f.api.Restrict(none)
	testza.AssertEqual(t, Yes, mayDelete(), "nobody knows yet")

	conn, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	remove := func() error {
		return conn.Clientset.CoreV1().Pods("ns-000").Delete(Writing(context.Background(), nil), "pod-0000000", metav1.DeleteOptions{})
	}
	testza.AssertEqual(t, 0, f.told())
	testza.AssertNotNil(t, remove())
	testza.AssertEqual(t, 1, f.told())
	testza.AssertEqual(t, No, mayDelete())
	asked := f.reviews()
	for range 20 {
		testza.AssertNotNil(t, remove())
		mayDelete()
	}
	testza.AssertEqual(t, 1, f.told(), "many refusals tell no more than one")
	testza.AssertEqual(t, asked, f.reviews())

	f.api.Restrict(all)
	testza.AssertEqual(t, No, mayDelete())
	f.outage.Refuse()
	testza.AssertNotNil(t, f.listPods(context.Background()))
	f.await(t, StatusError)
	f.outage.Restore()
	f.await(t, StatusConnected)
	eventually(t, "the answer after the outage", func() bool { return mayDelete() == Yes })
}

// Nobody waits longer than they want to: a slow answer is told of when it is
// there, and until a new one is there the old one holds.
func TestMayNow(t *testing.T) {
	f := restricted(t, &synthetic.Rules{Everywhere: []authv1.ResourceRule{rule("get", "pods")}})
	hold := make(chan struct{})
	f.mu.Lock()
	f.hold = hold
	f.mu.Unlock()
	a := Access{Verb: "delete", GVR: "core.v1.pods", Namespace: "ns-000", Name: "p"}
	for range 10 {
		testza.AssertEqual(t, NotKnown, f.m.MayNow(f.id, a))
	}
	testza.AssertEqual(t, 0, f.told())
	close(hold)
	eventually(t, "the news of the rules", func() bool { return f.told() == 1 })
	testza.AssertEqual(t, NotKnown, f.m.MayNow(f.id, a), "the rules prove nothing")
	eventually(t, "the news", func() bool { return f.told() == 2 })
	testza.AssertEqual(t, No, f.m.MayNow(f.id, a))
	testza.AssertEqual(t, 2, f.reviews())

	conn, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	conn.rights.mu.Lock()
	for q, k := range conn.rights.known {
		k.at = k.at.Add(-2 * rightsLife)
		conn.rights.known[q] = k
	}
	conn.rights.mu.Unlock()
	testza.AssertEqual(t, No, f.m.MayNow(f.id, a), "the old answer")
	eventually(t, "the new ones", func() bool { return f.told() == 4 })
	testza.AssertEqual(t, 4, f.reviews())
}

// The gate lets a review pass as a read, on a cluster that klados may not write
// to as well, and nothing that only looks like one.
func TestGate_OnlyReviewsPassAsReads(t *testing.T) {
	var mu sync.Mutex
	var reached []string
	for _, base := range []string{"", "/k8s/clusters/c-1"} {
		outage := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			reached = append(reached, r.Method+" "+r.URL.EscapedPath())
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{}")
		}))
		for _, refuses := range []bool{false, true} {
			m := NewManager(func(string, any) {}, nil, noopLogger())
			m.QuickMonitorForTest()
			if refuses {
				m.RefuseWrites()
			}
			t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL() + base}))
			testza.AssertNoError(t, m.LoadKubeconfigs(nil))
			id := string(onlyID(t, m, "prod"))
			testza.AssertNoError(t, m.Connect(context.Background(), id))
			conn, err := m.GetConnection(id)
			testza.AssertNoError(t, err)
			client, err := rest.HTTPClientFor(conn.Config)
			testza.AssertNoError(t, err)
			send := func(ctx context.Context, method, path string) error {
				req, err := http.NewRequestWithContext(ctx, method, outage.URL()+path, strings.NewReader("{}"))
				testza.AssertNoError(t, err)
				resp, err := client.Do(req)
				if err == nil {
					_ = resp.Body.Close()
				}
				return err
			}
			const api = "/apis/authorization.k8s.io/v1/"
			for _, ctx := range []context.Context{context.Background(), ReadsOnly(context.Background()), DryRuns(context.Background())} {
				for _, review := range []string{"selfsubjectaccessreviews", "selfsubjectrulesreviews"} {
					testza.AssertNoError(t, send(ctx, http.MethodPost, base+api+review))
				}
				mu.Lock()
				reached = nil
				mu.Unlock()
				for _, other := range []string{
					"DELETE " + base + api + "selfsubjectaccessreviews", "PUT " + base + api + "selfsubjectaccessreviews", "PATCH " + base + api + "selfsubjectrulesreviews",
					"POST " + base + api + "selfsubjectaccessreviews/x", "POST " + base + api + "subjectaccessreviews", "POST " + base + "/apis/authorization.k8s.io/v1/namespaces/x/localsubjectaccessreviews",
					"POST " + base + "/apis/rbac.authorization.k8s.io/v1/clusterroles",
					"POST " + base + "/api/v1/namespaces/x/services/y/proxy" + api + "selfsubjectaccessreviews",
					"POST " + base + "/api/v1/namespaces/x/pods/y/proxy" + api + "selfsubjectaccessreviews",
					"POST " + base + "/apis%2Fauthorization.k8s.io%2Fv1%2Fselfsubjectaccessreviews",
					"POST " + base + "/x/.." + api + "selfsubjectaccessreviews",
					"POST /elsewhere" + api + "selfsubjectaccessreviews",
					"POST " + base + api + "selfsubjectaccessreviews/",
				} {
					method, path, _ := strings.Cut(other, " ")
					_, refused := errors.AsType[*WriteRefusedError](send(ctx, method, path))
					testza.AssertTrue(t, refused, other)
				}
				mu.Lock()
				for _, r := range reached {
					testza.AssertTrue(t, strings.HasPrefix(r, "GET "), "%s reached the cluster", r)
				}
				mu.Unlock()
			}
			_ = m.DisconnectAll()
		}
	}
}
