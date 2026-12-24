package synthetic_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	khelm "github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// What client-go's metadata client sends (and source.RESTAPI for a
// metadata step).
const (
	metadataListAccept  = "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1, application/json"
	metadataWatchAccept = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1, application/json"
)

func TestParseSpecSecrets(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=10,secrets=300,helm_secrets=900,helm_payload_kb=50,partial=false")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1200, cfg.Count[synthetic.GVRSecrets])
	testza.AssertEqual(t, 900, cfg.HelmSecrets)
	testza.AssertEqual(t, 50<<10, cfg.HelmPayloadBytes)
	testza.AssertTrue(t, cfg.IgnoreMetadata)
	testza.AssertContains(t, cfg.String(), "helm_secrets=900,helm_payload_kb=50")
	testza.AssertContains(t, cfg.String(), "partial=false")

	cfg, err = synthetic.ParseSpec("pods=10,helm_secrets=5,partial=true")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 5, cfg.Count[synthetic.GVRSecrets])
	testza.AssertEqual(t, 70<<10, cfg.HelmPayloadBytes)
	testza.AssertFalse(t, cfg.IgnoreMetadata)

	cfg, err = synthetic.ParseSpec("pods=10")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0, cfg.Count[synthetic.GVRSecrets], "no Secrets unless asked for")
	for _, bad := range []string{"pods=1,partial=maybe", "pods=1,partial", "pods=1,secrets=x"} {
		_, err := synthetic.ParseSpec(bad)
		testza.AssertNotNil(t, err, bad)
	}
}

type secret struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Metadata   struct {
		Name          string            `json:"name"`
		Namespace     string            `json:"namespace"`
		UID           string            `json:"uid"`
		Labels        map[string]string `json:"labels"`
		ManagedFields []any             `json:"managedFields"`
	} `json:"metadata"`
	Type string            `json:"type"`
	Data map[string]string `json:"data"`
	Spec any               `json:"spec"`
}

type secretList struct {
	Kind       string   `json:"kind"`
	APIVersion string   `json:"apiVersion"`
	Items      []secret `json:"items"`
}

func secretsCluster(t *testing.T, cfg synthetic.Config) (*synthetic.Cluster, *httptest.Server) {
	if cfg.Count == nil {
		cfg.Count = map[string]int{synthetic.GVRSecrets: 120, synthetic.GVRPods: 20}
		cfg.HelmSecrets, cfg.HelmPayloadBytes = 90, 4096
	}
	if cfg.Namespaces == 0 {
		cfg.Namespaces = 4
	}
	c := synthetic.New(cfg)
	srv := httptest.NewServer(c.Handler())
	t.Cleanup(srv.Close)
	return c, srv
}

func getJSON(t *testing.T, rawURL, accept string, out any) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	testza.AssertNoError(t, err)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	defer res.Body.Close()
	if out != nil {
		testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(out))
	}
	return res
}

func listSecrets(t *testing.T, srv *httptest.Server, fieldSelector, accept string) secretList {
	t.Helper()
	var l secretList
	getJSON(t, srv.URL+"/api/v1/secrets?resourceVersion=0&fieldSelector="+url.QueryEscape(fieldSelector), accept, &l)
	return l
}

// Helm release Secrets look like Helm's (section 22.2): type, labels, one
// data key release holding base64 of base64 of the release; type= and
// type!= split them from the Opaque and TLS Secrets.
func TestSecretsAndTypeSelectors(t *testing.T) {
	c, srv := secretsCluster(t, synthetic.Config{})
	testza.AssertLen(t, listSecrets(t, srv, "", "").Items, 120)

	helm := listSecrets(t, srv, "type=helm.sh/release.v1", "")
	testza.AssertLen(t, helm.Items, 90)
	statuses := map[string]int{}
	namespaces := map[string]map[string]bool{}
	for _, s := range helm.Items {
		testza.AssertEqual(t, "helm.sh/release.v1", s.Type)
		testza.AssertTrue(t, strings.HasPrefix(s.Metadata.Name, "sh.helm.release.v1.release-"), s.Metadata.Name)
		l := s.Metadata.Labels
		testza.AssertEqual(t, "helm", l["owner"])
		testza.AssertTrue(t, strings.HasSuffix(s.Metadata.Name, "."+l["name"]+".v"+l["version"]), "%s labels %v", s.Metadata.Name, l)
		testza.AssertNotEqual(t, "", l["modifiedAt"])
		statuses[l["status"]]++
		if namespaces[l["name"]] == nil {
			namespaces[l["name"]] = map[string]bool{}
		}
		namespaces[l["name"]][s.Metadata.Namespace] = true
		testza.AssertLen(t, s.Data, 1)
		release := s.Data["release"]
		testza.AssertLen(t, release, 4096)
		inner, err := base64.StdEncoding.DecodeString(release)
		testza.AssertNoError(t, err, "the API's base64")
		_, err = base64.StdEncoding.DecodeString(string(inner))
		testza.AssertNoError(t, err, "Helm's base64")
		rel, err := khelm.DecodeRelease(&corev1.Secret{Type: corev1.SecretType(s.Type), Data: map[string][]byte{"release": inner}})
		testza.AssertNoError(t, err, "the release decodes as Helm's")
		testza.AssertEqual(t, l["name"], rel.Name)
		testza.AssertEqual(t, s.Metadata.Namespace, rel.Namespace)
		testza.AssertEqual(t, l["version"], strconv.Itoa(rel.Version))
		testza.AssertEqual(t, l["status"], rel.Info.Status.String())
		testza.AssertTrue(t, rel.Chart.Metadata.Name != "" && rel.Chart.Metadata.Version != "", "chart %+v", rel.Chart.Metadata)
		testza.AssertFalse(t, rel.Info.LastDeployed.IsZero())
		testza.AssertLen(t, s.Metadata.ManagedFields, 1)
	}
	testza.AssertEqual(t, 30, len(namespaces), "three revisions per release")
	for rel, ns := range namespaces {
		testza.AssertLen(t, ns, 1, "the revisions of %s share a namespace", rel)
	}
	testza.AssertEqual(t, 60, statuses["superseded"])
	testza.AssertTrue(t, statuses["deployed"] > 0 && statuses["failed"] > 0, "%v", statuses)

	other := listSecrets(t, srv, "type!=helm.sh/release.v1", "")
	testza.AssertLen(t, other.Items, 30)
	types := map[string]int{}
	for _, s := range other.Items {
		types[s.Type]++
		testza.AssertFalse(t, strings.HasPrefix(s.Metadata.Name, "sh.helm"), s.Metadata.Name)
	}
	testza.AssertEqual(t, 2, len(types), "%v", types)
	testza.AssertTrue(t, types["Opaque"] > 0 && types["kubernetes.io/tls"] > 0, "%v", types)
	testza.AssertLen(t, listSecrets(t, srv, "type=Opaque", "").Items, types["Opaque"])
	testza.AssertEqual(t, 10, types["kubernetes.io/tls"], "a third of the others are TLS")
	_, mixed := secretsCluster(t, synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 1200}, HelmSecrets: 1000, HelmPayloadBytes: 64})
	testza.AssertLen(t, listSecrets(t, mixed, "type=kubernetes.io/tls", "").Items, 67, "whatever the share of Helm release Secrets")

	// Spread evenly: the list's arrival order mixes them.
	all := listSecrets(t, srv, "", "")
	firstHelm := strings.HasPrefix(all.Items[0].Metadata.Name, "sh.helm")
	testza.AssertTrue(t, strings.HasPrefix(all.Items[1].Metadata.Name, "sh.helm") != firstHelm ||
		strings.HasPrefix(all.Items[2].Metadata.Name, "sh.helm") != firstHelm, "Helm and other Secrets interleave")

	// Get, by Helm's name and in its namespace only.
	s := helm.Items[7]
	var got secret
	res := getJSON(t, srv.URL+"/api/v1/namespaces/"+s.Metadata.Namespace+"/secrets/"+s.Metadata.Name, "", &got)
	testza.AssertEqual(t, http.StatusOK, res.StatusCode)
	testza.AssertEqual(t, s.Metadata.UID, got.Metadata.UID)
	for _, path := range []string{
		"/api/v1/namespaces/not-" + s.Metadata.Namespace + "/secrets/" + s.Metadata.Name,
		"/api/v1/namespaces/" + s.Metadata.Namespace + "/secrets/sh.helm.release.v1.release-99999.v1",
		"/api/v1/namespaces/" + s.Metadata.Namespace + "/secrets/sh.helm.release.v1.release-00000.v9",
	} {
		testza.AssertEqual(t, http.StatusNotFound, getJSON(t, srv.URL+path, "", nil).StatusCode, path)
	}
	for i := range 120 {
		testza.AssertEqual(t, c.Name(synthetic.GVRSecrets, i), all.Items[i].Metadata.Name)
	}

	// A field selector on a field Secrets do not have.
	testza.AssertEqual(t, http.StatusBadRequest, getJSON(t, srv.URL+"/api/v1/secrets?fieldSelector=spec.bogus%3Dx", "", nil).StatusCode)
}

func TestMetadataListsAndGets(t *testing.T) {
	_, srv := secretsCluster(t, synthetic.Config{})
	var pods struct {
		Kind       string `json:"kind"`
		APIVersion string `json:"apiVersion"`
		Metadata   struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
		Items []map[string]any `json:"items"`
	}
	res := getJSON(t, srv.URL+"/api/v1/pods?resourceVersion=0", metadataListAccept, &pods)
	testza.AssertEqual(t, "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1", res.Header.Get("Content-Type"))
	testza.AssertEqual(t, "PartialObjectMetadataList", pods.Kind)
	testza.AssertEqual(t, "meta.k8s.io/v1", pods.APIVersion)
	testza.AssertNotEqual(t, "", pods.Metadata.ResourceVersion)
	testza.AssertLen(t, pods.Items, 20)
	for _, p := range pods.Items {
		testza.AssertEqual(t, "PartialObjectMetadata", p["kind"])
		testza.AssertEqual(t, "meta.k8s.io/v1", p["apiVersion"])
		testza.AssertLen(t, p, 3, "apiVersion, kind and metadata only: %v", p)
		meta := p["metadata"].(map[string]any)
		testza.AssertLen(t, meta["managedFields"], 3, "managedFields as generated")
		testza.AssertNotNil(t, meta["ownerReferences"])
	}

	helm := listSecrets(t, srv, "type=helm.sh/release.v1", metadataListAccept)
	testza.AssertEqual(t, "PartialObjectMetadataList", helm.Kind)
	testza.AssertLen(t, helm.Items, 90)
	for _, s := range helm.Items {
		testza.AssertEqual(t, "PartialObjectMetadata", s.Kind)
		testza.AssertEqual(t, "", s.Type)
		testza.AssertNil(t, s.Data)
		testza.AssertEqual(t, "helm", s.Metadata.Labels["owner"])
	}

	// A list asking for PartialObjectMetadata (not ...List) gets full
	// objects, as application/json is acceptable too.
	var full secretList
	getJSON(t, srv.URL+"/api/v1/secrets?resourceVersion=0", metadataWatchAccept, &full)
	testza.AssertEqual(t, "SecretList", full.Kind)

	var one map[string]any
	s := helm.Items[0]
	res = getJSON(t, srv.URL+"/api/v1/namespaces/"+s.Metadata.Namespace+"/secrets/"+s.Metadata.Name, metadataWatchAccept, &one)
	testza.AssertEqual(t, "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1", res.Header.Get("Content-Type"))
	testza.AssertEqual(t, "PartialObjectMetadata", one["kind"])
	testza.AssertNil(t, one["data"])
}

type event struct {
	Type   string         `json:"type"`
	Object map[string]any `json:"object"`
}

// watchEvents opens a watch and returns its events as they arrive.
func watchEvents(t *testing.T, rawURL, accept string) <-chan event {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	testza.AssertNoError(t, err)
	req.Header.Set("Accept", accept)
	res, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, http.StatusOK, res.StatusCode)
	out := make(chan event, 1024)
	go func() {
		defer res.Body.Close()
		defer close(out)
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var e event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				out <- e
			}
		}
	}()
	return out
}

func next(t *testing.T, events <-chan event) event {
	t.Helper()
	select {
	case e, ok := <-events:
		testza.AssertTrue(t, ok, "watch ended")
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("no watch event")
	}
	return event{}
}

// Watches honour as=PartialObjectMetadata for events and bookmarks; with
// IgnoreMetadata (partial=false) every response is a full object.
func TestMetadataWatches(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		t.Run(map[bool]string{false: "honoured", true: "partial=false"}[ignore], func(t *testing.T) {
			c, srv := secretsCluster(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, IgnoreMetadata: ignore})
			wantKind := "PartialObjectMetadata"
			if ignore {
				wantKind = "Pod"
			}
			events := watchEvents(t, srv.URL+"/api/v1/pods?watch=true&sendInitialEvents=true&resourceVersionMatch=NotOlderThan&allowWatchBookmarks=true", metadataWatchAccept)
			for range 3 {
				e := next(t, events)
				testza.AssertEqual(t, "ADDED", e.Type)
				testza.AssertEqual(t, wantKind, e.Object["kind"])
				testza.AssertNotNil(t, e.Object["metadata"].(map[string]any)["managedFields"])
				testza.AssertEqual(t, ignore, e.Object["spec"] != nil)
			}
			bookmark := next(t, events)
			testza.AssertEqual(t, "BOOKMARK", bookmark.Type)
			testza.AssertEqual(t, wantKind, bookmark.Object["kind"])
			testza.AssertEqual(t, "true", bookmark.Object["metadata"].(map[string]any)["annotations"].(map[string]any)["k8s.io/initial-events-end"])

			testza.AssertNoError(t, c.Update(synthetic.GVRPods, 1))
			testza.AssertNoError(t, c.Delete(synthetic.GVRPods, 2))
			for _, typ := range []string{"MODIFIED", "DELETED"} {
				e := next(t, events)
				testza.AssertEqual(t, typ, e.Type)
				testza.AssertEqual(t, wantKind, e.Object["kind"])
				testza.AssertEqual(t, ignore, e.Object["status"] != nil)
			}
			// An idle watch's bookmark (after 5 s).
			if !ignore {
				e := next(t, events)
				testza.AssertEqual(t, "BOOKMARK", e.Type)
				testza.AssertEqual(t, "PartialObjectMetadata", e.Object["kind"])
				testza.AssertEqual(t, "meta.k8s.io/v1", e.Object["apiVersion"])
			}

			var list map[string]any
			res := getJSON(t, srv.URL+"/api/v1/pods?resourceVersion=0", metadataListAccept, &list)
			testza.AssertEqual(t, map[bool]string{false: "PartialObjectMetadataList", true: "PodList"}[ignore], list["kind"])
			testza.AssertEqual(t, !ignore, strings.Contains(res.Header.Get("Content-Type"), "as=PartialObjectMetadataList"))
			stats := c.Stats()
			testza.AssertEqual(t, int64(1), stats["pods watch metadata"].Requests, "%v", stats)
			testza.AssertEqual(t, int64(1), stats["pods list metadata"].Requests, "counted as asked, %v", stats)
		})
	}
}

// Stats count requests, objects, bytes before and after gzip, and Helm
// payload bytes, per request kind.
func TestStatsCountPayloadBytesPerRequestKind(t *testing.T) {
	c, srv := secretsCluster(t, synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 120}, HelmSecrets: 90, HelmPayloadBytes: 4096, Gzip: true})
	get := func(path, accept string) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		testza.AssertNoError(t, err)
		req.Header.Set("Accept", accept)
		req.Header.Set("Accept-Encoding", "gzip")
		res, err := http.DefaultTransport.RoundTrip(req)
		testza.AssertNoError(t, err)
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	get("/api/v1/secrets?resourceVersion=0&fieldSelector="+url.QueryEscape("type=helm.sh/release.v1"), metadataListAccept)
	s := c.Stats()["secrets list metadata"]
	testza.AssertEqual(t, int64(1), s.Requests)
	testza.AssertEqual(t, int64(90), s.Objects)
	testza.AssertEqual(t, int64(0), s.PayloadBytes)
	testza.AssertTrue(t, s.Bytes > 90*400 && s.WireBytes > 0, "%+v", s)

	get("/api/v1/secrets?resourceVersion=0", "application/json")
	s = c.Stats()["secrets list full"]
	testza.AssertEqual(t, int64(120), s.Objects)
	testza.AssertEqual(t, int64(90*4096), s.PayloadBytes)
	testza.AssertTrue(t, s.WireBytes > 0 && s.WireBytes < s.Bytes, "gzip-compressed above 128 KB: %+v", s)
	testza.AssertTrue(t, s.WireBytes > int64(90*4096)*6/10, "payloads compress poorly, as Helm's do: %+v", s)

	get("/api/v1/secrets?resourceVersion=0&fieldSelector="+url.QueryEscape("type!=helm.sh/release.v1"), "application/json")
	testza.AssertEqual(t, int64(90*4096), c.Stats()["secrets list full"].PayloadBytes, "no Helm payload outside Helm Secrets")

	name, ns := c.Name(synthetic.GVRSecrets, 1), c.Namespace(synthetic.GVRSecrets, 1)
	testza.AssertTrue(t, strings.HasPrefix(name, "sh.helm"), name)
	get("/api/v1/namespaces/"+ns+"/secrets/"+name, "application/json")
	testza.AssertEqual(t, int64(4096), c.Stats()["secrets get full"].PayloadBytes)
}

// A Store with the Secrets plan (section 22.3) reads each step's Secrets
// once, in process (where the step's selector arrives in the list options
// and the Source cuts objects down) and over HTTP (where the server answers
// the metadata request, so no Helm payload is served).
func TestSecretsPlanStore(t *testing.T) {
	for name, overHTTP := range map[string]bool{"in process": false, "over HTTP": true} {
		t.Run(name, func(t *testing.T) {
			c, srv := secretsCluster(t, synthetic.Config{})
			var conn source.Connector = c.Connector()
			if overHTTP {
				var err error
				conn, err = synthetic.HTTPConnector(srv.URL)
				testza.AssertNoError(t, err)
			}
			plans := realtimetest.NewPlans()
			plans.Set("fake", synthetic.GVRSecrets, realtimetest.SecretsPlan(false, realtime.FullSweepAlways))
			s := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
				Sources: source.NewFactory(conn, options(), nil), Grace: time.Minute, Plans: plans})
			t.Cleanup(s.Close)
			st := acquire(t, s, synthetic.GVRSecrets, "")
			realtimetest.Eventually(t, "live", func() bool { return st.Status().State == realtime.StateLive && count(st) == 120 })
			snap, cancel := st.Subscribe(nop{})
			cancel()
			metadata := 0
			for _, r := range snap {
				helm := strings.HasPrefix(r.Name, "sh.helm")
				testza.AssertEqual(t, helm, r.Fidelity() == realtime.FidelityMetadata, r.Name)
				if helm {
					metadata++
					var obj secret
					testza.AssertNoError(t, json.Unmarshal(r.Object.JSON(), &obj))
					testza.AssertEqual(t, "helm.sh/release.v1", obj.Type, "filled from the selector")
					testza.AssertNil(t, obj.Data)
				}
			}
			testza.AssertEqual(t, 90, metadata)
			stats := c.Stats()
			if overHTTP {
				testza.AssertEqual(t, int64(0), stats["secrets list metadata"].PayloadBytes+stats["secrets list full"].PayloadBytes+
					stats["secrets watch metadata"].PayloadBytes+stats["secrets watch full"].PayloadBytes, "%v", stats)
				testza.AssertEqual(t, int64(90), stats["secrets list metadata"].Objects)
				testza.AssertEqual(t, int64(30), stats["secrets list full"].Objects)
			} else {
				testza.AssertEqual(t, int64(120), stats["secrets list full"].Objects, "each step lists its own Secrets: %v", stats)
			}
		})
	}
}

// A field label the kind does not support is a 400, as a real apiserver
// answers it ("field label not supported"), over HTTP and in process, on
// lists and watches; the plan's 400 fallback depends on it.
func TestUnsupportedFieldLabelsAreBadRequests(t *testing.T) {
	c, srv := secretsCluster(t, synthetic.Config{})
	for _, path := range []string{
		"/api/v1/pods?fieldSelector=" + url.QueryEscape("type=helm.sh/release.v1"),
		"/api/v1/pods?watch=true&fieldSelector=" + url.QueryEscape("type!=helm.sh/release.v1"),
		"/api/v1/secrets?fieldSelector=" + url.QueryEscape("spec.nodeName=node-0"),
		"/api/v1/secrets?fieldSelector=" + url.QueryEscape("involvedObject.uid=u"),
	} {
		var st struct {
			Kind    string `json:"kind"`
			Code    int    `json:"code"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		res := getJSON(t, srv.URL+path, "", &st)
		testza.AssertEqual(t, http.StatusBadRequest, res.StatusCode, path)
		testza.AssertEqual(t, "Status", st.Kind, path)
		testza.AssertEqual(t, "BadRequest", st.Reason, path)
		testza.AssertContains(t, st.Message, "field label not supported", path)
	}
	for _, sel := range []string{"metadata.name=x", "metadata.namespace=ns-000"} {
		testza.AssertEqual(t, http.StatusOK, getJSON(t, srv.URL+"/api/v1/pods?fieldSelector="+url.QueryEscape(sel), "", nil).StatusCode, sel)
	}

	api, err := c.Connector().API(realtime.SourceKey{Context: "c", GVR: synthetic.GVRPods})
	testza.AssertNoError(t, err)
	_, err = api.List(context.Background(), metav1.ListOptions{FieldSelector: "type=helm.sh/release.v1"}, func(*unstructured.Unstructured) {})
	testza.AssertTrue(t, apierrors.IsBadRequest(err), err)
	_, err = c.Connector().API(realtime.SourceKey{Context: "c", GVR: synthetic.GVRSecrets, FieldSelector: "spec.nodeName=n"})
	testza.AssertTrue(t, apierrors.IsBadRequest(err), err)
}
