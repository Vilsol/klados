package app

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/uitest"
)

// A start asks no cluster but the one that is to be on screen, and that one
// nothing twice.
func TestStart_AsksWhatItNeeds(t *testing.T) {
	m := uitest.New(t, two())
	prod, staging := m.Clusters["prod"], m.Clusters["staging"]
	r := open(t, m, 0, 0)
	testza.AssertLen(t, slices.Concat(prod.Asked(), staging.Asked()), 0)
	r.sh.OpenCluster(prod.ID)
	r.rows(30)
	r.close()

	before := len(prod.Asked())
	r = open(t, m, 0, 0)
	r.rows(30)
	times := func(question string) (n int) {
		for _, asked := range prod.Asked()[before:] {
			if asked == question {
				n++
			}
		}
		return n
	}
	// The last place where Prometheus is looked for.
	r.until("the metrics to be looked for", func() bool { return times("GET /api/v1/namespaces/default/services") > 0 })
	testza.AssertEqual(t, 1, times("GET /api/v1/namespaces/monitoring/services"))
	testza.AssertEqual(t, 1, times("GET /api/v1"))
	testza.AssertEqual(t, 1, times("POST /apis/authorization.k8s.io/v1/selfsubjectrulesreviews"))
	testza.AssertLessOrEqual(t, times("GET /api/v1/pods"), 2, prod.Asked()[before:]) // a list and a watch
	testza.AssertLen(t, staging.Asked(), 0)
}
