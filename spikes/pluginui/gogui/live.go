package main

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/spikes/pluginui/live"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

var (
	liveGuest = flag.String("live-guest", "", "the cert-manager-ui Wasm guest (bin/pluginui-guest.wasm): adds a live Certificate tab over the fake cluster, in process")
	liveRO    = flag.Bool("read-only", false, "start the live entry with read-only mode on")
)

// The live entry: the Certificate tab fed by the realtime object watch, its
// Renew button running the plugin's Wasm command through
// PluginService.InvokeCommand. A loop plays cert-manager: it completes a
// renewal 8 s after it starts (new revision, Issuing removed) and flips the
// Ready condition's message every 5 s, so the tab visibly follows the object.
func init() {
	extraEntries = func(wake func()) ([]Entry, error) {
		if *liveGuest == "" {
			return nil, nil
		}
		ctx := logging.Setup()
		cert, err := live.Certificate("shop", "shop-tls", time.Now())
		if err != nil {
			return nil, err
		}
		eng, err := live.Start(ctx, live.Options{Spec: "pods=200,nodes=3,churn=0", Guest: *liveGuest, Certificates: []map[string]any{cert}})
		if err != nil {
			return nil, err
		}
		if err := eng.SetReadOnly(*liveRO); err != nil {
			return nil, err
		}
		c, err := live.CertificateTemplate()
		if err != nil {
			return nil, err
		}
		tab, err := eng.OpenTab(c, "shop", "shop-tls", live.ModeEvaluate, wake)
		if err != nil {
			return nil, err
		}
		go playCertManager(ctx, eng)
		mk := func(name, title string, ro bool) Entry {
			return Entry{
				Name: name, Title: title, Subject: "shop/shop-tls",
				View: func() tmpl.View {
					if eng.ReadOnly() != ro {
						_ = eng.SetReadOnly(ro)
						tab.Refresh()
					}
					v, _ := tab.View()
					return v
				},
				Now:       time.Now,
				OnCommand: tab.Run,
			}
		}
		return []Entry{
			mk("live.certificate", "LIVE · cert-manager-ui · fake cluster · read-only off", false),
			mk("live.certificate.read-only", "LIVE · cert-manager-ui · fake cluster · read-only ON", true),
		}, nil
	}
}

func playCertManager(ctx context.Context, eng *live.Engine) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var issuingSince time.Time
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n++
		if o, ok := eng.CRD.Get(live.Certificates.Resource, "shop", "shop-tls"); !ok || (n%5 != 0 && !hasCondition(o, "Issuing")) {
			continue
		}
		_ = eng.CRD.Mutate(live.Certificates.Resource, "shop", "shop-tls", func(o map[string]any) {
			st := o["status"].(map[string]any)
			var kept []any
			issuing := false
			for _, c := range st["conditions"].([]any) {
				m := c.(map[string]any)
				if m["type"] == "Issuing" {
					issuing = true
					if issuingSince.IsZero() {
						issuingSince = time.Now()
					}
					if time.Since(issuingSince) > 8*time.Second {
						now := time.Now().UTC()
						st["revision"] = toInt(st["revision"]) + 1
						st["notBefore"] = now.Format(time.RFC3339)
						st["notAfter"] = now.Add(90 * 24 * time.Hour).Format(time.RFC3339)
						st["renewalTime"] = now.Add(60 * 24 * time.Hour).Format(time.RFC3339)
						issuingSince = time.Time{}
						continue
					}
				}
				if m["type"] == "Ready" && n%5 == 0 {
					m["message"] = fmt.Sprintf("Certificate is up to date and has not expired (checked %s)", time.Now().Format("15:04:05"))
				}
				kept = append(kept, m)
			}
			if !issuing {
				issuingSince = time.Time{}
			}
			st["conditions"] = kept
		})
	}
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

func hasCondition(o map[string]any, typ string) bool {
	st, _ := o["status"].(map[string]any)
	cs, _ := st["conditions"].([]any)
	for _, c := range cs {
		if m, _ := c.(map[string]any); m["type"] == typ {
			return true
		}
	}
	return false
}
