package exec

import (
	"testing"

	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/internal/testenv"
)

// A mutex's timer from a synctest bubble must not be reused outside it.
func init() { deadlock.Opts.TimerPool = deadlock.TimerPoolDisabled }

func TestMain(m *testing.M) {
	testenv.Main(m)
}
