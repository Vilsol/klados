package app

import (
	"slices"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/detail"
)

// newRestore takes in what the shell does not know of how the last run ended.
func (a *App) newRestore() {
	saved := a.b.Saved()
	if left := saved.Left[saved.Active]; left.Tab != "" {
		a.chosen[left.Object.GVR] = left.Tab
	}
	a.svc.Session.Read(func(s *session.Session) { a.logsLeft = slices.Clone(s.BottomLogs) })
}

// tabToKeep is the tab of the open object for the next run. A terminal is not
// opened by itself: it would start a shell.
func (a *App) tabToKeep() string {
	if a.page == nil || a.page.on == detail.Terminal {
		return ""
	}
	return a.page.on
}

// comeBackBelow opens the logs that the bottom panel had, of clusters that are
// connected by themselves. The panel stays closed if it was.
func (a *App) comeBackBelow(w *gui.Window) {
	snap := a.sh.Snapshot()
	if len(a.logsLeft) == 0 || !a.sh.Ready() {
		return
	}
	logs := a.logsLeft
	a.logsLeft = nil
	open := a.bottom.Open()
	for _, l := range logs {
		if kc, ok := snap.Context(cluster.ContextID(l.ClusterContext)); ok && kc.Status != cluster.StatusDisconnected {
			t := a.logsBelow(w, realtime.ObjectRef{Context: l.ClusterContext, GVR: podsGVR, Namespace: l.Namespace, Name: l.Pod})
			t.left = true
			a.bottom.Go(t)
		}
	}
	a.bottom.SetOpen(open)
}

func (a *App) keepBelow() {
	logs := a.logsLeft
	for _, t := range a.bottom.Tabs() {
		if key, ok := a.svc.App.StateContextID(t.ref.Context); ok && t.what == "Logs" {
			logs = append(logs, session.BottomLog{ClusterContext: key, Namespace: t.ref.Namespace, Pod: t.ref.Name})
		}
	}
	a.svc.Session.Update(func(s *session.Session) { s.BottomLogs = logs })
}
