package manifest_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	. "github.com/Vilsol/klados/internal/ui/manifest"
)

const (
	aSecret   = "apiVersion: v1\nkind: Secret\nmetadata: {name: s, namespace: ns-000}\n"
	hidesThem = "what the cluster said is hidden, as it may quote a value"
)

// shows is all that there is to see of an Item.
func (w *writer) shows(i *Item) string {
	now := w.Detail(i)
	out := i.Says() + "\n" + now.Says + "\n" + fmt.Sprint(now.Fields)
	for _, l := range now.Changes {
		out += "\n" + l.Text
	}
	return out
}

// An answer of the API server about a Secret is shown if it cannot quote a value, and
// otherwise once the user asks for the values of that one.
func TestApply_SecretRefused(t *testing.T) {
	w := write(t, true, Options{})
	for _, c := range []struct {
		code                int
		reason, says, field string
		want                string
	}{
		{422, "Invalid", "no v4lue", "stringData.pin", "line 4: stringData.pin: what the cluster said of this is hidden, as it may quote a value"},
		{400, "BadRequest", `admission webhook "w" denied the request: v4lue`, "", hidesThem},
		{409, "AlreadyExists", `admission webhook "w" denied the request: v4lue`, "", hidesThem},
		{403, "Forbidden", `secrets "s" is forbidden: ValidatingAdmissionPolicy 'p' with binding 'b' denied request: v4lue is forbidden: User x`, "", hidesThem},
		{500, "InternalError", "failed to create typed patch object: .stringData.pin: expected string, got &value.valueUnstructured{Value:v4lue}", "", hidesThem},
		{403, "Forbidden", `secrets "s" is forbidden: User "u" cannot patch resource "secrets"`, "", `secrets "s" is forbidden: User "u" cannot patch resource "secrets"`},
		{404, "NotFound", `namespaces "ns-000" not found`, "", `namespaces "ns-000" not found`},
	} {
		causes := ""
		if c.field != "" {
			causes = fmt.Sprintf(`{"reason":"FieldValueInvalid","message":%q,"field":%q}`, c.says, c.field)
		}
		for _, dry := range []bool{true, false} {
			w.status(c.code, fmt.Sprintf(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d,"message":%q,"details":{"causes":[%s]}}`, c.reason, c.code, c.says, causes), func(r *http.Request) bool {
				return r.Method == http.MethodPatch && isDry(r) == dry
			})
			w.types(aSecret + "stringData: {pin: v4lue}\n")
			w.checked()
			how := "is left out: "
			if !dry {
				w.sent()
				how = "failed: "
			}
			i := w.Items[0]
			testza.AssertEqual(t, how+c.want, i.Says(), c.says)
			testza.AssertNotContains(t, w.shows(i), "v4lue")
			if hides := strings.Contains(c.says, "v4lue"); hides {
				w.Reveal(i, true)
				testza.AssertContains(t, w.Detail(i).Says, "v4lue")
				testza.AssertNotContains(t, i.Says(), "v4lue", "the list has it, of all of them")
				w.Reveal(i, false)
				testza.AssertNotContains(t, w.shows(i), "v4lue")
			} else {
				testza.AssertNil(t, w.Detail(i).Values)
			}
			w.Back()
			for _, p := range w.Session.Problems() {
				testza.AssertNotContains(t, p.Message, "v4lue")
			}
		}
	}
}

// A Secret that nobody tried hides its values too, also as it comes out of a List, and what
// is shown of one is of no other.
func TestApply_SecretUntried(t *testing.T) {
	w := write(t, true, Options{})
	inside := func(name string) string {
		return "- {apiVersion: v1, kind: Secret, metadata: {name: " + name + ", namespace: made}, data: {pin: djRsdWU=}, stringData: {pin: v4lue}}\n"
	}
	w.types("{apiVersion: v1, kind: Namespace, metadata: {name: made}}\n---\napiVersion: v1\nkind: List\nitems:\n" + inside("a") + inside("b"))
	w.checked()
	a, b := w.Items[1], w.Items[2]
	hidden := func(i *Item) bool {
		all := w.shows(i)
		return strings.Contains(all, "pin: (hidden)") && !strings.Contains(all, "djRsdWU=") && !strings.Contains(all, "v4lue")
	}
	testza.AssertContains(t, a.Says(), "not tried: its namespace is made with it")
	testza.AssertTrue(t, hidden(a) && hidden(b), w.shows(a), w.shows(b))
	w.Reveal(a, true)
	testza.AssertContains(t, w.shows(a), "pin: v4lue")
	testza.AssertTrue(t, hidden(b), w.shows(b))
	w.Back()
	w.checked()
	testza.AssertTrue(t, hidden(w.Items[1]), "another check begins anew")
	testza.AssertNil(t, w.Detail(w.Items[0]).Values, "a Namespace has none")
}
