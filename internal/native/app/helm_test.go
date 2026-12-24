package app

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

type release struct {
	namespace, status string
	revision          int
}

// releases are those that the labels of the Secrets of a cluster say: the last
// revision of each.
func releases(t *testing.T, c *uitest.Cluster) map[string]release {
	r := httptest.NewRequest("GET", "/api/v1/secrets?fieldSelector=type%3Dhelm.sh/release.v1", nil)
	w := httptest.NewRecorder()
	c.API.Handler().ServeHTTP(w, r)
	var got struct {
		Items []struct {
			Metadata struct {
				Namespace string
				Labels    map[string]string
			}
		}
	}
	must(t, json.Unmarshal(w.Body.Bytes(), &got))
	out := map[string]release{}
	for _, s := range got.Items {
		l := s.Metadata.Labels
		if v, _ := strconv.Atoi(l["version"]); v > out[l["name"]].revision {
			out[l["name"]] = release{s.Metadata.Namespace, l["status"], v}
		}
	}
	return out
}

func payloads(c *uitest.Cluster) (bytes int64) {
	for _, s := range c.API.Stats() {
		bytes += int64(s.PayloadBytes)
	}
	return bytes
}

// Checks 27, 28 and 61 to 65.
func TestChecksOfHelm(t *testing.T) {
	const secrets = synthetic.GVRSecrets
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: 10, secrets: 30}, HelmSecrets: 23, HelmPayloadBytes: 8 << 10, Namespaces: 3}})
	m.AllowWrites = true
	prod := m.Clusters["prod"]
	want := releases(t, prod)
	testza.AssertLen(t, want, 8)
	name := func(i int) string { return fmt.Sprintf("release-%05d", i) }
	chart := func(i int) string { return fmt.Sprintf("chart-%d-1.%d.0", i%5, want[name(i)].revision) }
	before := payloads(prod)
	u := start(t, m)
	u.click("item", "prod")
	u.counts(10)

	u.check("27 the Secrets are there without what Helm keeps in them", func(u *user) {
		u.press("Ctrl+K")
		u.types("secrets")
		u.press("Enter")
		u.reads("grid", "Secrets", " 30 items, Live")
		u.click("button", "Type")
		u.reads("item", "sh.helm.release.v1."+name(0)+".v1", "Type helm.sh/release.v1")
		testza.AssertEqual(u, before, payloads(prod))
	})

	u.check("28 a Secret of Helm shows its key when it is open", func(u *user) {
		u.click("item", "sh.helm.release.v1."+name(0)+".v1")
		u.click("tab", "Data")
		u.sees("group", "release")
		u.press("Escape")
	})

	u.check("61 the palette opens the Helm releases, one row for each", func(u *user) {
		u.press("Ctrl+K")
		u.types("helm")
		u.sees("item", "Helm Releases, Kind helm")
		u.press("Enter")
		u.reads("grid", "Helm Releases", " 8 items, Live")
		for i := range 8 {
			r := want[name(i)]
			u.reads("item", name(i), fmt.Sprintf("Namespace %s, Status %s%s, Revision rev %d, Chart %s, ", r.namespace, string(r.status[0]-'a'+'A'), r.status[1:], r.revision, chart(i)))
		}
		testza.AssertGreater(u, payloads(prod), before)
	})

	u.check("62 they are sorted by name, the other way too", func(u *user) {
		for _, way := range []string{"upwards", "downwards"} {
			u.click("button", "Name")
			u.reads("button", "Name", "sorted "+way)
			u.until("the order "+way, func() bool {
				rows := u.items()
				for i, row := range rows {
					if way == "downwards" {
						i = 7 - i
					}
					if row != name(i) {
						return false
					}
				}
				return len(rows) == 8
			})
		}
	})

	u.check("63 a release that failed says so, with its revision and chart", func(u *user) {
		failed := 0
		for want[name(failed)].status != "failed" {
			failed++
		}
		u.click("item", name(failed))
		u.sees("group", "Overview of HelmRelease "+name(failed))
		for _, text := range []string{"Failed", fmt.Sprintf("Revision %d failed", want[name(failed)].revision), strings.Replace(chart(failed), "-1.", " 1.", 1)} {
			u.wait("text", text, "in view", func(h thing) bool { return !h.hidden })
		}
		u.client.shot("helm-release", 1)
		u.click("tab", "YAML")
		u.sees("textarea", "YAML of HelmRelease "+name(failed))
		u.client.shot("helm-release-yaml", 1)
	})

	u.check("klados does not claim that it could change one", func(u *user) {
		u.press("Escape", "Delete")
		u.sees("group", "Nothing was changed: a Helm release is rolled back and uninstalled on its own page")
		testza.AssertLen(u, prod.Writes(), 0)
	})
}
