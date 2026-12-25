package services

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
)

// The dialog that asks is open meanwhile: the namespaces are asked about at once.
func TestRefusalOfSome_AsksAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := &AppService{clusterMgr: &cluster.Manager{}}
		var objects []ObjectName
		for i := range 30 {
			objects = append(objects, ObjectName{fmt.Sprint("ns-", i%10), fmt.Sprint("p-", i)})
		}
		began := time.Now()
		why := app.refusalOfSome("k1", "delete", "core.v1.pods", objects, func(a cluster.Access) cluster.Verdict {
			time.Sleep(time.Second)
			if a.Namespace == "ns-3" || a.Namespace == "ns-1" {
				return cluster.No
			}
			return cluster.NotKnown
		})
		testza.AssertEqual(t, "The cluster does not let you delete pods in the namespaces ns-1 and ns-3: 6 of these 30 objects will be refused", why)
		testza.AssertTrue(t, time.Since(began) < 3*time.Second, "it took %v", time.Since(began))
	})
}
