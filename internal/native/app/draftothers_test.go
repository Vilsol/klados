package app

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	theDeployment = "/apis/apps/v1/namespaces/ns-000/deployments/app-0000000"
	theSecret     = "/api/v1/namespaces/ns-000/secrets/s"
	secretOfNs    = "apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n  namespace: ns-000\ntype: Opaque\n"
)

// ofOthers is a cluster where others manage fields of a Deployment and a Secret.
func ofOthers(t *testing.T) (*user, *uitest.Cluster) {
	t.Helper()
	cluster := two()
	cluster["prod"].Count[synthetic.GVRDeployments] = 1
	u, prod := writer(t, cluster)
	scales(t, prod, 5)
	prod.Others(t, theSecret, secretOfNs+"data: {password: dGhlaXJz}\n", map[string]string{"data.password": "vault"})
	return u, prod
}

func scales(t *testing.T, prod *uitest.Cluster, replicas int) {
	t.Helper()
	prod.Others(t, theDeployment, strings.Replace(scaled, "replicas: 9", fmt.Sprintf("replicas: %d\n  paused: false", replicas), 1), map[string]string{"spec.replicas": "kube-controller-manager"})
}

// The fields that others manage are shown as they are and as they would be. By the
// keyboard they are left out, and the comparison is then the one of what is sent.
func TestApply_LeavesOutFieldsOfOthers(t *testing.T) {
	const of = "Deployment ns-000/app-0000000"
	u, prod := ofOthers(t)
	u.desk.clipboard = twoObjects + "---\n" + strings.Replace(scaled, "replicas: 9", "replicas: 9\n  minReadySeconds: 7", 1)
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	u.sees("group", "Apply 2 objects to prod?")
	u.sees("text", "1 new, 1 changed, 1 left out")
	u.sees("group", "Applying this to prod would change 1 field of 1 object that others manage, such as an autoscaler or another tool.")
	u.reads("item", of, "is left out, as it would change what others manage: kube-controller-manager: spec.replicas")
	u.isAt("group", "Objects")
	u.sees("grid", "Fields of "+of+" that others manage")
	u.sees("group", "spec.replicas, managed by kube-controller-manager, now 5, would become 9")
	u.misses("textarea", "Changes of "+of)
	u.misses("button", "All …")

	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch })
	u.tabTo(of + ": Leave those fields out")
	u.press("Enter")
	<-held
	u.off("button", "Apply 2 objects")
	release()
	u.sees("group", "Apply 3 objects to prod?")
	u.isAt("button", of+": Leave those fields out")
	u.reads("item", of, "would be changed, without 1 field of others")
	u.reads("textarea", "Changes of "+of, "1 added, 0 removed")
	u.tabTo(of + ": Take them over")
	u.press("Space")
	u.reads("item", of, "would be changed, with 1 field taken over")
	u.reads("textarea", "Changes of "+of, "3 added, 2 removed") // one is the note of who manages what
	u.tabTo(of + ": Leave the object out")
	u.press("Enter")
	u.sees("group", "Apply 2 objects to prod?")
	u.misses("textarea", "Changes of "+of)
	u.tabTo(of + ": Leave those fields out")
	u.press("Enter")
	u.sees("group", "Apply 3 objects to prod?")
	u.tabTo("Apply 3 objects")
	testza.AssertLen(t, prod.Writes(), 0)
	u.press("Enter")
	u.sees("group", "Applied in prod")
	u.reads("item", of, "changed, without 1 field of others")
	testza.AssertEqual(t, []string{freshPod, oldPod, "PATCH " + theDeployment}, prod.Writes())
}

// What changed since is asked about again, and only that is sent then.
func TestApply_AsksAgain(t *testing.T) {
	const of = "Deployment ns-000/app-0000000"
	u, prod := ofOthers(t)
	u.desk.clipboard = scaled + "---\n" + twoObjects
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	u.click("button", of+": Take them over")
	scales(t, prod, 6)
	u.click("button", "Apply 3 objects")
	u.sees("group", "Take over fields that others manage?")
	u.sees("group", "1 object not sent yet, as something changed since you were asked. Applying this to prod would change 1 field of 1 object that others manage, such as an autoscaler or another tool.")
	u.sees("text", "1 created, 1 changed, 1 left out")
	u.sees("group", "spec.replicas, managed by kube-controller-manager, now 6, would become 9")
	u.isAt("group", "Objects")
	u.off("button", "Apply")
	testza.AssertEqual(t, []string{freshPod, oldPod}, prod.Writes())
	u.press("Escape")
	u.sees("text", "Discard what you wrote?")
	u.sees("text", "Not all of it was sent to prod.")
	u.press("Escape")
	u.click("button", of+": Take them over")
	u.click("button", "Apply 1 object")
	u.sees("group", "Applied in prod")
	u.reads("item", of, "changed, with 1 field taken over")
	testza.AssertEqual(t, []string{freshPod, oldPod, "PATCH " + theDeployment}, prod.Writes())
}

// One answer does for all of the objects. The values of a Secret are not in the
// table, and what strangers wrote is written so that it changes nothing around it.
func TestApply_AnswersForAll(t *testing.T) {
	u, prod := ofOthers(t)
	prod.Others(t, "/api/v1/namespaces/ns-000/configmaps/web", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: web, namespace: ns-000}\ndata: {text: "+strings.Repeat("long", 200)+"}\n", map[string]string{"data.text": "h\u202epa", "data.more": "hpa"})
	u.desk.clipboard = scaled + "---\n" + secretOfNs + "stringData: {password: ours}\n---\n" + "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: web, namespace: ns-000}\ndata: {text: short, more: x}\n"
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	u.sees("group", "Take over fields that others manage?")
	u.sees("group", "Applying this to prod would change 4 fields of 3 objects that others manage, such as an autoscaler or another tool.")
	u.off("button", "Apply")
	u.press("Down")
	u.sees("group", "data.password, managed by vault. They differ. The values are not shown.")
	testza.AssertEqual(t, 0, strings.Count(u.outline(), "dGhlaXJz"))
	u.press("Down")
	u.sees("group", "data.more, managed by hpa, now not set, would become \"x\"")
	u.sees("group", `data.text, managed by h\u202epa, now "longlong…`)
	u.click("button", "All 3 objects: Take them over")
	u.sees("group", "Apply 3 objects to prod?")
	u.click("button", "All 3 objects: Leave those fields out")
	u.reads("item", "Secret ns-000/s", "stays as it is, without 1 field of others")
	u.reads("item", "ConfigMap ns-000/web", "stays as it is, without 2 fields of others")
	u.click("button", "All 3 objects: Leave the objects out")
	u.off("button", "Apply")
	u.press("Escape", "Tab", "Enter")
	u.misses("dialog", "…")
	testza.AssertLen(t, prod.Writes(), 0)
}

// refusesSecret answers for one Secret as the API server does for a value that it does not
// take, which it quotes.
func refusesSecret(value string) func(http.Handler) http.Handler {
	return func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch || !strings.HasSuffix(r.URL.Path, "/secrets/refused") {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Invalid","code":422,"message":"no %[1]s","details":{"causes":[{"reason":"FieldValueInvalid","message":"Invalid value: %[1]s: too short","field":"data[password]"}]}}`, value)
		})
	}
}

// The values of a Secret are in nothing that the window shows, says or gives to be copied
// before the user asks for those of that one, nor after they hid them.
func TestApply_HidesTheValuesOfSecrets(t *testing.T) {
	const theirs, ours = "dGhlaXJz", "b3Vycy1wbDRudGVk" // ours-pl4nted
	u, prod := ofOthers(t)
	prod.Wrap(refusesSecret("ours-pl4nted"))
	said := func() string {
		out := u.outline()
		for _, h := range u.look() {
			out += "\n" + h.Label + " " + h.Value + " " + h.Description
		}
		return out
	}
	nothing := func() {
		t.Helper()
		for _, value := range []string{theirs, ours, "ours-pl4nted"} {
			testza.AssertNotContains(t, said(), value)
		}
	}
	refused := strings.Replace(secretOfNs, "name: s", "name: refused", 1) + "stringData: {password: ours-pl4nted}\n"
	u.desk.clipboard = secretOfNs + "stringData: {password: ours-pl4nted, added: ours-pl4nted}\n---\n" + refused
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	u.reads("item", "Secret ns-000/refused", "is left out: data[password]: what the cluster said of this is hidden")
	u.reads("item", "Secret ns-000/s", "vault") // the end of the check moves the choice there
	u.click("item", "Secret ns-000/refused")
	u.sees("button", "Reveal values of Secret ns-000/refused")
	nothing()
	u.click("button", "Reveal values of Secret ns-000/refused")
	u.sees("group", "Secret ns-000/refused is left out: data[password]: Invalid value: ours-pl4nted: too short")

	u.click("item", "Secret ns-000/s")
	u.sees("group", "data.password, managed by vault. They differ. The values are not shown.")
	testza.AssertNotContains(t, said(), theirs)
	u.click("button", "Reveal values of Secret ns-000/s")
	u.sees("group", `data.password, managed by vault, now "`+theirs+`", would become "`+ours+`"`)
	u.click("button", "Hide values of Secret ns-000/s")
	u.click("button", "Secret ns-000/s: Take them over")
	copied := func() string {
		u.click("textarea", "Changes of Secret ns-000/s")
		u.press("Ctrl+A", "Ctrl+C")
		return u.desk.clipboard
	}
	testza.AssertContains(t, copied(), "password: (hidden)\n  added: (hidden)\n  password: (hidden, changed)\n")
	testza.AssertNotContains(t, said(), theirs)
	testza.AssertNotContains(t, said(), ours)
	u.click("button", "Reveal values of Secret ns-000/s")
	testza.AssertContains(t, copied(), "password: "+theirs+"\n  added: "+ours+"\n  password: "+ours+"\n")
	testza.AssertContains(t, said(), ours)
	u.click("button", "Hide values of Secret ns-000/s")
	u.click("item", "Secret ns-000/refused")
	u.click("button", "Hide values of Secret ns-000/refused")
	nothing()

	u.click("item", "Secret ns-000/s")
	u.click("button", "Reveal values of Secret ns-000/s")
	u.click("button", "Back to the text")
	u.press("Ctrl+Enter")
	u.sees("button", "Reveal values of Secret ns-000/…")
	nothing()

	u.click("button", "Secret ns-000/s: Take them over")
	u.click("button", "Reveal values of Secret ns-000/s")
	u.click("button", "Apply 1 object")
	u.reads("item", "Secret ns-000/s", "changed, with 1 field taken over")
	testza.AssertEqual(t, []string{"PATCH " + theSecret}, prod.Writes())
}

func TestScreensOfOthers(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("needs NATIVE_SCREENSHOTS")
	}
	for _, c := range []struct {
		name          string
		width, height int
		light         bool
	}{{"dark-1280", 1280, 800, false}, {"light-1280", 1280, 800, true}, {"dark-700", 700, 700, false}, {"light-700", 700, 700, true}, {"least", 520, 480, false}} {
		u, prod := ofOthers(t)
		prod.Others(t, "/api/v1/namespaces/ns-000/configmaps/web", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: web, namespace: ns-000}\ndata: {text: "+strings.Repeat("long", 200)+", b: theirs, c: theirs, d: theirs, e: theirs, f: theirs}\n", map[string]string{"data.text": "h\u202epa", "data.b": "argocd-controller", "data.c": "argocd-controller", "data.d": "argocd-controller", "data.e": "argocd-controller", "data.f": "argocd-controller"})
		u.client.resize(c.width, c.height)
		if c.light {
			u.w.SetTheme(look.ThemeLight)
		}
		_, err := soft.NewRenderer(u.w, 1)
		must(t, err)
		u.desk.clipboard = twoObjects + "---\n" + strings.Replace(scaled, "replicas: 9", "replicas: 9\n  minReadySeconds: 7", 1)
		u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
		u.sees("group", "Apply 2 objects to prod?")
		u.client.shot("others-one-"+c.name, 1)
		u.click("button", "Deployment ns-000/app-0000000: Leave those fields out")
		u.sees("group", "Apply 3 objects to prod?")
		u.client.shot("others-left-"+c.name, 1)
		u.press("Escape", "Tab", "Enter")
		u.misses("dialog", "…")
		u.desk.clipboard = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: web, namespace: ns-000}\ndata: {text: short, b: ours, c: ours, d: ours, e: ours, f: ours}\n---\n" + secretOfNs + "stringData: {password: ours}\n---\n" + scaled
		u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
		u.sees("group", "Take over fields that others manage?")
		u.client.shot("others-many-"+c.name, 1)
		u.click("button", "ConfigMap ns-000/web: Take them over")
		u.press("Tab")
		u.client.shot("others-taken-"+c.name, 1)
		u.tabTo("Changes of ConfigMap ns-000/web")
		u.client.shot("others-diff-"+c.name, 1)
		if c.name != "least" {
			u.click("item", "Secret ns-000/s")
			u.click("button", "Secret ns-000/s: Take them over")
			u.client.shot("secret-hidden-"+c.name, 1)
			u.click("button", "Reveal values of Secret ns-000/s")
			u.client.shot("secret-shown-"+c.name, 1)
		}
		u.client.close()
	}
}
