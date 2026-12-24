package inproc

import (
	"os"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// What config.json exempts from the check may be checked here, and nothing else
// may be exempt.
func TestTLSVerify_OnlyStricterHere(t *testing.T) {
	const skip = "insecureSkipTLSVerify"
	m := uitest.New(t, two())
	m.CheckTLS(t)
	a, b := ids(t, m)
	path, before := configured(t, func(cfg *config.Config) {
		cfg.Clusters = map[string]*config.ClusterPrefs{string(a): {InsecureSkipTLSVerify: new(true)}}
	})
	c := start(t, m)
	refused := func(name string) {
		t.Helper()
		c.status(name, cluster.StatusError)
		testza.AssertEqual(t, cluster.ProblemCertificate, c.context(name).Problem.Kind)
		testza.AssertEqual(t, cluster.Unverified(""), c.context(name).Unverified)
	}
	c.connected("a")
	testza.AssertEqual(t, cluster.UnverifiedBySettings, c.context("a").Unverified)
	c.Connect(b)
	testza.AssertTrue(t, c.Setting(b, skip).Locked)
	testza.AssertNotNil(t, c.SaveSetting(b, skip, true))
	refused("b")

	testza.AssertNoError(t, c.SaveSetting(a, skip, false))
	refused("a")
	c.ResetSetting(a, skip)
	c.status("a", cluster.StatusConnected)
	c.Activate(a)
	testza.AssertNoError(t, c.SaveSetting(a, skip, false))
	refused("a")
	testza.AssertNoError(t, c.svc.App.SetLastActiveContext(string(a)))
	c.stop()

	// The next start connects by itself, and does not send anything first.
	asked := len(m.Clusters["a"].Asked())
	c = start(t, m)
	refused("a")
	testza.AssertEqual(t, asked, len(m.Clusters["a"].Asked()))
	c.stop()
	after, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(after))
}

// The desktop app has not started since the switch was one for every cluster.
func TestTLSNotice_IsReadOnce(t *testing.T) {
	m := uitest.New(t, two())
	m.CheckTLS(t)
	path, before := configured(t, func(cfg *config.Config) { cfg.InsecureSkipTLSVerify = true })
	for _, first := range []bool{true, false} {
		c := start(t, m)
		var issues *services.KubeconfigIssues
		c.WatchIssues(t.Context(), func(i services.KubeconfigIssues) { issues = &i })
		c.Until(t, "the issues", func() bool { return issues != nil })
		testza.AssertEqual(t, first, issues.TLSNotice != "")
		if first {
			testza.AssertContains(t, issues.TLSNotice, "does not check the certificate of a, b.")
			c.DismissTLSNotice()
			c.Until(t, "the notice to go", func() bool { return issues.TLSNotice == "" })
		}
		c.connected("a", "b")
		c.stop()
	}
	after, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(after))
}
