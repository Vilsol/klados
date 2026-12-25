package tone

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestOf(t *testing.T) {
	for word, want := range map[string]string{
		"Running": OK, "TRUE": OK, "Pending": Info, "PodInitializing": Info, "Terminating": Warn, "NotReady": Error, "Stalled": Error, "Deployed": OK, "Pending Upgrade": Info, "Superseded": "",
		"CrashLoopBackOff": Error, "Init:CrashLoopBackOff": Error, "Init:0/1": "", "ClusterIP": "", "": "",
		strings.Repeat("running", 100): "",
	} {
		testza.AssertEqual(t, want, Of(word), word)
	}
}
