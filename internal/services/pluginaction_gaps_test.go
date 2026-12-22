package services

import (
	"context"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// togglingPanels turns read-only mode on when RunAction reads a row, which is
// after its own check.
type togglingPanels struct {
	*fakePanels
	readRow func()
}

type togglingPanel struct {
	LivePanel
	readRow func()
}

func (p togglingPanels) Shown(rev uint64) (ShownPanel, bool) {
	s, ok := p.fakePanels.Shown(rev)
	s.Live = togglingPanel{s.Live, p.readRow}
	return s, ok
}

func (p togglingPanel) Row(ctx context.Context, table string, row ActionRow) (ui.Row, bool, error) {
	p.readRow()
	return p.LivePanel.Row(ctx, table, row)
}

func TestRunAction_ReadOnlyBetweenTheCheckAndTheWrite(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": viewTab})
	db := pod("db", "u-db", map[string]any{"suspend": true})
	d.api.put(podPath("db"), db)
	d.panels.rows["0 db"] = ui.Row{Object: db, Version: 7}
	d.svc.SetActionPanels(togglingPanels{d.panels, func() {
		testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	}})
	req := d.open("detailTab", "tab", "0:row:suspend", pod("web", "u1", nil))
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
	res := d.run(req)
	testza.AssertEqual(t, 0, len(d.did), "it ran on a read-only cluster")
	assertRefused(t, RefusedReadOnly, res)
}

// An effect that really writes, with the connection lost before the answer.
func TestRunAction_WriteWhoseConnectionBreaks(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	e := actionEffects["patch"]
	e.run = func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
		// The API server got the write and does not answer.
		d.api.mu.Lock()
		time.AfterFunc(100*time.Millisecond, func() {
			d.outage.Refuse()
			d.api.mu.Unlock()
		})
		return ActionOutcome{}, s.resourceSvc.engine.Delete(ctx, c.Context, podsGVR, "default", "web")
	}
	actionEffects["patch"] = e
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	res := d.run(req)
	testza.AssertEqual(t, ActionUncertain, res.Status, "%s: %s", res.Refusal, res.Message)
	testza.AssertEqual(t, res, d.run(req), "and it is not sent again")
}

// Arguments a command would not get stop it, also where it has no target.
func TestRunAction_CommandWithArguments(t *testing.T) {
	d := newDoor(t, map[string]string{"bar": "schema: ui/1.0\nslot: page\nid: bar\nlabel: Bar\nblocks:\n  - actions:\n      - {label: Args, command: c, mutates: true, args: {n: \"1\"}}\n"})
	assertRefused(t, RefusedUnsupported, d.run(d.open("page", "bar", "0:args", nil)))
}

// The native client's mode refuses whatever changes the cluster.
func TestRunAction_ForcedReadOnly(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	d.svc.appService.ForceReadOnly()
	assertRefused(t, RefusedReadOnly, d.run(d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))))
	testza.AssertEqual(t, 0, len(d.did))
}
