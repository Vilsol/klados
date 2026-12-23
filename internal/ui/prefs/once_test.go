package prefs

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestForOnePod(t *testing.T) {
	m, _, _ := page(t, `{"schemaVersion":1,"volumeBrowser":{"image":"busybox","readOnly":true,"nodeSelector":{"disk":"ssd"}},"clusters":{"k1":{"volumeBrowser":{"mountPath":"/data"}}}}`)
	o := ForOnePod(m.store, "k1", func() {})
	lines := map[string]Line{}
	for _, l := range o.Lines(Volumes) {
		lines[l.Path] = l
	}
	testza.AssertLen(t, lines, 7)
	testza.AssertEqual(t, "busybox", lines["volumeBrowser/image"].Text)
	testza.AssertEqual(t, "/data", lines["volumeBrowser/mountPath"].Text)
	testza.AssertEqual(t, "disk=ssd", lines["volumeBrowser/nodeSelector"].Text)
	testza.AssertNotEqual(t, "", lines["volumeBrowser/readOnly"].Locked)
	cfg, err := o.Browser()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "", cfg.Image+cfg.MountPath, "nothing was changed")

	testza.AssertNotNil(t, o.Choose(lines["volumeBrowser/readOnly"].Setting, 1), "config.json protects with it")
	o.Type(lines["volumeBrowser/image"].Setting, "alpine:edge")
	o.Type(lines["volumeBrowser/nodeSelector"].Setting, "")
	o.Type(lines["volumeBrowser/mountPath"].Setting, "no")
	testza.AssertFalse(t, o.Settled())
	o.Type(lines["volumeBrowser/mountPath"].Setting, "/mnt/volume")
	testza.AssertTrue(t, o.Settled())
	cfg, err = o.Browser()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "alpine:edge", cfg.Image, "what klados has without a setting is a change, too")
	testza.AssertEqual(t, "/mnt/volume", cfg.MountPath)
	testza.AssertEqual(t, map[string]string{}, cfg.NodeSelector)
	testza.AssertNil(t, cfg.Tolerations)
}
