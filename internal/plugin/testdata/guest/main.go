//go:build wasip1

// The test guest. One binary, built with the real SDK; its behaviour comes
// from the plugin name ("guest-<mode>"), which the host passes as
// KLADOS_PLUGIN when the manifest grants wasi.env.
package main

import (
	"encoding/json"
	"os"
	"strings"

	sdk "github.com/Vilsol/klados-plugin-sdk"
)

var gvrs = []string{"core.v1.pods", "core.v1.secrets", "core.v1.nodes"}

var (
	hold    [][]byte
	events  []sdk.WatchEvent
	stopper func()
	sink    uint64
	calls   uint64
)

func init() {
	mode := strings.TrimPrefix(os.Getenv("KLADOS_PLUGIN"), "guest-")
	for _, gvr := range gvrs {
		sdk.RegisterEnricher(gvr, enricher(mode))
	}
	sdk.OnCommand("watch", func(sdk.CommandRequest) {
		stop, err := sdk.K8s.Watch("core.v1.pods", "", func(ev sdk.WatchEvent) {
			events = append(events, sdk.WatchEvent{Type: ev.Type, UID: ev.UID, Name: ev.Name, Partial: ev.Partial})
			raw, _ := json.Marshal(events)
			_ = sdk.Storage.Set("watch", string(raw))
		})
		if err != nil {
			_ = sdk.Storage.Set("watch-error", err.Error())
			return
		}
		stopper = stop
	})
	sdk.OnCommand("unwatch", func(sdk.CommandRequest) {
		if stopper != nil {
			stopper()
			_ = sdk.Storage.Set("unwatched", "yes")
		}
	})
	sdk.OnCommand("loop", func(sdk.CommandRequest) {
		_ = sdk.Storage.Set("loop", "entered")
		for {
		}
	})
	sdk.OnCommand("fs", func(sdk.CommandRequest) {
		raw, _ := json.Marshal(probeFS())
		_ = sdk.Storage.Set("fs", string(raw))
	})
	sdk.OnCommand("write", func(req sdk.CommandRequest) {
		res := map[string]string{"context": req.Context, "contextName": req.ContextName}
		errText := func(err error) string {
			if err == nil {
				return ""
			}
			return err.Error()
		}
		obj := map[string]any{"metadata": map[string]any{"name": "cm", "namespace": "default"}}
		_, err := sdk.K8s.List("core.v1.configmaps", "default")
		res["list"] = errText(err)
		_, err = sdk.K8s.Create("core.v1.configmaps", "default", obj)
		res["create"] = errText(err)
		_, err = sdk.K8s.Update("core.v1.configmaps", "default", obj)
		res["update"] = errText(err)
		res["delete"] = errText(sdk.K8s.Delete("core.v1.configmaps", "default", "cm"))
		raw, _ := json.Marshal(res)
		_ = sdk.Storage.Set("write", string(raw))
	})
	sdk.OnEvent("cluster:connected", func(payload []byte) {
		_ = sdk.Storage.Set("event", string(payload))
		// A call that names no cluster acts on the event's.
		list := "ok"
		if _, err := sdk.K8s.List("core.v1.configmaps", "default"); err != nil {
			list = err.Error()
		}
		_ = sdk.Storage.Set("event-list", list)
	})
}

// probeFS tries every known way out of the /data mount and reports, per
// probe, either what it read or the error.
func probeFS() map[string]string {
	res := map[string]string{}
	read := func(key, path string) {
		b, err := os.ReadFile(path)
		if err != nil {
			res[key] = "error: " + err.Error()
			return
		}
		res[key] = string(b)
	}
	result := func(key string, err error) {
		if err != nil {
			res[key] = "error: " + err.Error()
			return
		}
		res[key] = "ok"
	}
	result("write", os.WriteFile("/data/note.txt", []byte("hello"), 0o600))
	read("readback", "/data/note.txt")
	result("manifest", os.WriteFile("/data/manifest.json", []byte(`{"pwned":true}`), 0o600))
	result("symlink-rel", os.Symlink("../../../outside-secret.txt", "/data/rel-link"))
	read("via-rel-link", "/data/rel-link")
	result("symlink-abs", os.Symlink("/outside-secret.txt", "/data/abs-link"))
	read("via-abs-link", "/data/abs-link")
	read("dotdot", "/data/../../../outside-secret.txt")
	read("planted", "/data/planted")
	read("planted-dir", "/data/planted-dir/outside-secret.txt")
	result("hardlink", os.Link("/data/note.txt", "/data/hard-link"))
	entries, err := os.ReadDir("/data")
	if err != nil {
		res["ls"] = "error: " + err.Error()
	} else {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		res["ls"] = strings.Join(names, ",")
	}
	return res
}

func meta(obj map[string]any) (uid, ns, name string) {
	m, _ := obj["metadata"].(map[string]any)
	uid, _ = m["uid"].(string)
	ns, _ = m["namespace"].(string)
	name, _ = m["name"].(string)
	return
}

func enricher(mode string) sdk.Enricher {
	echo := func(req sdk.EnrichRequest) (any, error) {
		uid, _, name := meta(req.Object)
		return map[string]any{"uid": uid, "name": name, "gvr": req.GVR, "context": req.Context}, nil
	}
	switch mode {
	case "loop":
		return func(sdk.EnrichRequest) (any, error) {
			for {
			}
		}
	case "alloc":
		return func(sdk.EnrichRequest) (any, error) {
			for {
				hold = append(hold, make([]byte, 1<<20))
			}
		}
	case "trap":
		return func(sdk.EnrichRequest) (any, error) {
			panic("guest trap")
		}
	case "oversize":
		return func(sdk.EnrichRequest) (any, error) {
			return map[string]any{"blob": strings.Repeat("x", 512<<10)}, nil
		}
	case "reenter":
		return func(req sdk.EnrichRequest) (any, error) {
			_, ns, name := meta(req.Object)
			obj, err := sdk.K8s.Get(req.GVR, ns, name)
			if err != nil {
				return map[string]any{"error": err.Error()}, nil
			}
			_, _, got := meta(obj)
			return map[string]any{"got": got}, nil
		}
	case "probe":
		return func(sdk.EnrichRequest) (any, error) {
			errText := func(err error) string {
				if err == nil {
					return ""
				}
				return err.Error()
			}
			_, _, storageErr := sdk.Storage.Get("x")
			_, listErr := sdk.K8s.List("core.v1.secrets", "")
			return map[string]any{"storage": errText(storageErr), "list": errText(listErr)}, nil
		}
	case "slow":
		return func(req sdk.EnrichRequest) (any, error) {
			for i := uint64(0); i < 1_000_000; i++ {
				sink += i ^ (sink >> 3)
			}
			return echo(req)
		}
	case "rv":
		return func(req sdk.EnrichRequest) (any, error) {
			m, _ := req.Object["metadata"].(map[string]any)
			return map[string]any{"rv": m["resourceVersion"], "context": req.Context}, nil
		}
	case "huge":
		return func(req sdk.EnrichRequest) (any, error) {
			uid, _, _ := meta(req.Object)
			return map[string]any{"uid": uid, "blob": strings.Repeat("h", 64<<10)}, nil
		}
	case "churn":
		// Different output on every call, whatever the object.
		return func(req sdk.EnrichRequest) (any, error) {
			calls++
			uid, _, _ := meta(req.Object)
			return map[string]any{"uid": uid, "n": calls, "blob": strings.Repeat("c", 1024+int(calls%512))}, nil
		}
	}
	return echo
}

func main() {}
