package helm

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// podAPI is a secretAPI whose pods end at once, in phase, with a log.
type podAPI struct {
	secretAPI
	phase corev1.PodPhase
	pod   *corev1.Pod
}

func (a *podAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	const pods = "/api/v1/namespaces/default/pods"
	switch {
	case r.URL.Path == "/api":
		reply(metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}})
	case r.URL.Path == "/apis":
		reply(metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList", APIVersion: "v1"}})
	case r.URL.Path == "/api/v1":
		reply(metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList", APIVersion: "v1"}, GroupVersion: "v1", APIResources: []metav1.APIResource{
			{Name: "pods", SingularName: "pod", Kind: "Pod", Namespaced: true, Verbs: metav1.Verbs{"get", "list", "watch", "create", "delete"}},
		}})
	case r.URL.Path == "/openapi/v2": // of nothing
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == pods+"/app-test/log":
		_, _ = io.WriteString(w, "connection refused\n")
	case r.URL.Path == pods && r.Method == http.MethodPost:
		a.pod = &corev1.Pod{}
		_ = json.NewDecoder(r.Body).Decode(a.pod)
		a.pod.Kind, a.pod.APIVersion, a.pod.UID, a.pod.ResourceVersion, a.pod.Status.Phase = "Pod", "v1", "u1", "1", a.phase
		reply(a.pod)
	case r.URL.Path == pods && r.URL.Query().Get("watch") != "":
		if r.URL.Query().Get("sendInitialEvents") == "true" {
			if a.pod != nil {
				reply(map[string]any{"type": "ADDED", "object": a.pod})
			}
			end := corev1.Pod{TypeMeta: metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"}}
			end.ResourceVersion, end.Annotations = "1", map[string]string{metav1.InitialEventsAnnotationKey: "true"}
			reply(map[string]any{"type": "BOOKMARK", "object": end})
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	case r.URL.Path == pods && r.Method == http.MethodGet:
		list := corev1.PodList{TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}, ListMeta: metav1.ListMeta{ResourceVersion: "1"}}
		if a.pod != nil {
			list.Items = []corev1.Pod{*a.pod}
		}
		reply(list)
	case strings.HasPrefix(r.URL.Path, pods) && a.pod != nil:
		reply(a.pod)
	default:
		a.secretAPI.ServeHTTP(w, r)
	}
}

// What the tests of a release wrote is there also, and above all, if they
// failed, and the time they may take is Helm's own if none is given.
func TestRunTests_LogsAndPhase(t *testing.T) {
	for phase, want := range map[corev1.PodPhase]string{corev1.PodSucceeded: "Success", corev1.PodFailed: "Failure", "": "None"} {
		t.Run(want, func(t *testing.T) {
			rel := &release.Release{Name: "app", Namespace: "default", Version: 1, Info: &release.Info{Status: common.StatusDeployed}}
			if phase != "" {
				rel.Hooks = []*release.Hook{{
					Name: "app-test", Kind: "Pod", Events: []release.HookEvent{release.HookTest},
					Manifest: "apiVersion: v1\nkind: Pod\nmetadata: {name: app-test, namespace: default}\n",
				}}
			}
			data, err := EncodeRelease(rel)
			testza.AssertNoError(t, err)
			s := makeReleaseSecret(t, "app", "default", 1, common.StatusDeployed, nil, "")
			s.Kind, s.APIVersion, s.Data = "Secret", "v1", map[string][]byte{"release": data}
			api := &podAPI{secretAPI: secretAPI{secrets: map[string]corev1.Secret{s.Name: s}}, phase: phase}
			srv := httptest.NewServer(api)
			t.Cleanup(srv.Close)
			t.Cleanup(srv.CloseClientConnections)

			actions := NewActions(nil, func(context.Context, string, string) (genericclioptions.RESTClientGetter, error) {
				cfg := &rest.Config{Host: srv.URL}
				return NewRESTClientGetter(cfg, clientcmd.NewDefaultClientConfig(clientcmdapi.Config{}, &clientcmd.ConfigOverrides{ClusterInfo: clientcmdapi.Cluster{Server: srv.URL}})), nil
			}, slog.DiscardHandler, nil)
			res, err := actions.Test(t.Context(), "ctx", "default", "app", TestOpts{})
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, want, res.Phase)
			testza.AssertEqual(t, phase != "", strings.Contains(res.Logs, "connection refused"), res.Logs)
		})
	}
}
