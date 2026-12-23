package app

import (
	"net/http"
	"os"
	"testing"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// How the frame of the window looks (NATIVE_SCREENSHOTS).
func TestScreensOfTheFrame(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			m := uitest.New(t, two())
			settings(t, `{"theme":"`+theme+`"}`)
			m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(30, api) })
			u := start(t, m)
			u.click("item", "prod")
			u.reads("grid", "Pods", "30 items, Live")
			u.w.SetFocus(sideID)
			u.types("kind0012")
			u.press("Ctrl+D", "Escape")
			for _, gvr := range []string{"core.v1.pods", "apps.v1.statefulsets"} {
				u.client.sh.Sidebar.ToggleFavorite(gvr)
			}
			u.click("treeitem", "Custom Resources")
			u.press("Home", "Down")
			u.client.shot("frame-"+theme+"-sidebar", 1)
			u.press("Escape", "Ctrl+K")
			u.client.shot("frame-"+theme+"-palette", 1)
			u.types("pod")
			u.client.shot("frame-"+theme+"-palette-query", 1)
			u.press("Escape")
			u.types("?")
			u.client.shot("frame-"+theme+"-help", 1)
			u.press("Escape")

			u.client.setTextSize(u.w, maxText)
			u.click("item", "pod-0000029")
			u.sees("group", "Overview of Pod pod-0000029")
			u.click("tab", "YAML")
			u.client.reads("yaml")
			u.client.shot("frame-"+theme+"-largest", 1)
			u.press("Ctrl+K")
			u.client.shot("frame-"+theme+"-largest-palette", 1)
			u.press("Escape")
			u.client.sh.CloseObject()
			u.client.setTextSize(u.w, 0)

			u.client.doing = append(u.client.doing, &shell.Change{Op: services.BulkDelete, Cluster: "prod", Objects: make([]realtime.ObjectKey, 30), Results: make([]services.BulkResult, 12)})
			m.Clusters["prod"].Net.Refuse()
			u.sees("button", "Connection: unreachable. What can be done")
			u.client.shot("frame-"+theme+"-trouble", 1)
			u.client.resize(480, 600)
			u.client.shot("frame-"+theme+"-trouble-narrow", 1)
			u.click("button", "Connection: unreachable. What can be done")
			u.client.shot("frame-"+theme+"-connection-narrow", 1)
			u.client.doing = nil
		})
	}
}
