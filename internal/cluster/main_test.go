package cluster

import (
	"testing"
	"time"

	"k8s.io/client-go/transport"

	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) {
	transport.CertCallbackRefreshDuration = 100 * time.Millisecond
	testenv.Main(m)
}
