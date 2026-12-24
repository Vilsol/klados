package config

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// A config.json from before the volume browser, or written by hand, has its
// defaults: without them its pods had no image, and no end.
func TestLoad_WithoutAVolumeBrowser(t *testing.T) {
	for _, file := range []string{`{"theme":"dark"}`, `{"theme":"dark","volumeBrowser":{}}`} {
		cfg, _ := loadFile(t, []byte(file))
		testza.AssertEqual(t, defaultVolumeBrowser(), cfg.ResolveForCluster("c").VolumeBrowser)
	}
	// No deadline is a choice.
	cfg, _ := loadFile(t, []byte(`{"volumeBrowser":{"image":"busybox"}}`))
	testza.AssertNil(t, cfg.ResolveForCluster("c").VolumeBrowser.ActiveDeadlineSeconds)
}

func TestLoad_NullsOfAHand(t *testing.T) {
	cfg, _ := loadFile(t, []byte(`{"schemaVersion":1,"metrics":{"c":null},"clusters":{"c":null},"columnPrefs":{"core.v1.pods":null},"portForwards":{"c":null},"savedFilters":{"core.v1.pods":null}}`))
	testza.AssertNil(t, cfg.ResolveForCluster("c").Metrics)
	_, err := cfg.Snapshot()
	testza.AssertNoError(t, err)
}
