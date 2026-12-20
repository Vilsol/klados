package shell

import (
	"sort"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestFuzzyRanking(t *testing.T) {
	cands := []string{"PodDisruptionBudgets", "Pods", "Deployments", "PersistentVolumeClaims", "Switch to prod"}
	rank := func(q string) []string {
		type sc struct {
			s string
			n int
		}
		var out []sc
		for _, c := range cands {
			if n, _, ok := Fuzzy(q, c); ok {
				out = append(out, sc{c, n})
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].n > out[j].n })
		names := make([]string, len(out))
		for i, x := range out {
			names[i] = x.s
		}
		return names
	}
	testza.AssertEqual(t, "Pods", rank("pods")[0])
	testza.AssertEqual(t, "PodDisruptionBudgets", rank("pdb")[0])
	testza.AssertEqual(t, "PersistentVolumeClaims", rank("pvc")[0])
	testza.AssertEqual(t, []string{"Deployments"}, rank("dpl"))
	testza.AssertLen(t, rank("xyz"), 0)
	_, pos, ok := Fuzzy("dpl", "Deployments")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, []int{0, 2, 3}, pos)
	_, _, ok = Fuzzy("", "anything")
	testza.AssertTrue(t, ok)
}

func TestChords(t *testing.T) {
	c, err := ParseChord("Control+Shift+N")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, Chord{Ctrl: true, Shift: true, Key: "N"}, c)
	testza.AssertEqual(t, "Ctrl+Shift+N", c.String())
	c, _ = ParseChord("ctrl+k")
	testza.AssertEqual(t, Chord{Ctrl: true, Key: "K"}, c)
	c, _ = ParseChord("Meta+,")
	testza.AssertEqual(t, Chord{Super: true, Key: ","}, c)
	c, _ = ParseChord("Control++")
	testza.AssertEqual(t, Chord{Ctrl: true, Key: "+"}, c)
	c, _ = ParseChord("Alt+left")
	testza.AssertEqual(t, Chord{Alt: true, Key: "Left"}, c)
	c, _ = ParseChord("f5")
	testza.AssertEqual(t, Chord{Key: "F5"}, c)
	for _, bad := range []string{"", "Control+", "Control", "Foo+Bar+K"} {
		_, err := ParseChord(bad)
		testza.AssertNotNil(t, err, bad)
	}
}

func TestSidebarBuild(t *testing.T) {
	kinds := map[string]Kind{
		"core.v1.pods":                        {GVR: "core.v1.pods", Kind: "Pod"},
		"networking.k8s.io.v1.ingressclasses": {GVR: "networking.k8s.io.v1.ingressclasses", Kind: "IngressClass"},
		"storage.k8s.io.v1.csidrivers":        {GVR: "storage.k8s.io.v1.csidrivers", Kind: "CSIDriver"},
		"cert-manager.io.v1.certificates":     {GVR: "cert-manager.io.v1.certificates", Kind: "Certificate"},
		"cert-manager.io.v1.issuers":          {GVR: "cert-manager.io.v1.issuers", Kind: "Issuer"},
		"apps.v1.controllerrevisions":         {GVR: "apps.v1.controllerrevisions", Kind: "ControllerRevision"},
		"core.v1.events":                      {GVR: "core.v1.events", Kind: "Event"},
		"helm.releases":                       {GVR: "helm.releases", Kind: "Release", GroupLabel: "Helm"},
		"example.com.v1.unserved":             {GVR: "example.com.v1.unserved", Kind: "Unserved"},
	}
	served := map[string]bool{"core.v1.pods": true, "cert-manager.io.v1.certificates": true, "cert-manager.io.v1.issuers": true,
		"apps.v1.controllerrevisions": true, "core.v1.events": true}
	gs := BuildSidebar(kinds, served)
	testza.AssertLen(t, gs, 8)
	w := gs[0]
	testza.AssertEqual(t, SidebarItem{GVR: "core.v1.pods", Title: "Pods", Enabled: true}, w.Items[0])
	testza.AssertEqual(t, SidebarItem{GVR: "apps.v1.deployments", Title: "deployments", Enabled: false}, w.Items[1])
	testza.AssertEqual(t, "IngressClasses", gs[1].Items[3].Title)
	testza.AssertEqual(t, "CSI Drivers", gs[3].Items[3].Title)
	testza.AssertEqual(t, "Helm", gs[6].Name)
	cr := gs[7]
	testza.AssertEqual(t, "Custom Resources", cr.Name)
	testza.AssertLen(t, cr.Items, 2)
	testza.AssertEqual(t, "cert-manager.io.v1.certificates", cr.Items[0].GVR)
	// nil served: nothing known yet, everything enabled.
	testza.AssertTrue(t, BuildSidebar(kinds, nil)[0].Items[1].Enabled)
}

func TestSplitGVRAndTheme(t *testing.T) {
	g, v, r := SplitGVR("networking.k8s.io.v1.ingresses")
	testza.AssertEqual(t, []string{"networking.k8s.io", "v1", "ingresses"}, []string{g, v, r})
	g, v, r = SplitGVR("core.v1.pods")
	testza.AssertEqual(t, []string{"", "v1", "pods"}, []string{g, v, r})
	testza.AssertEqual(t, "Policies", Kind{Kind: "Policy"}.Title())
	testza.AssertEqual(t, "Ingresses", Kind{Kind: "Ingress"}.Title())
	testza.AssertEqual(t, LightPalette, ResolveTheme("system", false, ""))
	testza.AssertEqual(t, DarkPalette, ResolveTheme("system", true, "nope"))
	testza.AssertEqual(t, uint32(0x22c55e), ResolveTheme("light", true, "#22c55e").Accent)
}
