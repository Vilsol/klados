//go:build wasip1

// The test guest. One binary, built with the real SDK; its behaviour comes
// from the plugin name ("guest-<mode>"), which the host passes as
// KLADOS_PLUGIN when the manifest grants wasi.env.
package main

import (
	"encoding/json"
	"errors"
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
		obj := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "cm", "namespace": "default"}}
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
	registerData()
	registerActions()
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

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func registerData() {
	sdk.RegisterData("echo", func(req sdk.DataRequest) (any, error) {
		calls++
		return map[string]any{"calls": calls, "context": req.Context, "contextName": req.ContextName, "target": req.Target, "args": req.Args, "settings": req.Settings}, nil
	})
	sdk.RegisterData("pods", func(req sdk.DataRequest) (any, error) {
		ns, _ := req.Args["ns"].(string)
		pods, err := sdk.K8s.List("core.v1.pods", ns)
		if err != nil {
			return nil, err
		}
		rows := []any{}
		for _, p := range pods {
			_, ns, name := meta(p)
			rows = append(rows, map[string]any{"name": name, "ns": ns})
		}
		return map[string]any{"pods": rows, "note": note}, nil
	})
	sdk.RegisterData("fail", func(sdk.DataRequest) (any, error) { return nil, errors.New("no luck\ntoday") })
	sdk.RegisterData("oversize", func(sdk.DataRequest) (any, error) { return strings.Repeat("x", 512<<10), nil })
	sdk.RegisterData("trap", func(sdk.DataRequest) (any, error) { panic("guest trap") })
	sdk.RegisterData("loop", func(sdk.DataRequest) (any, error) {
		for {
		}
	})
	sdk.RegisterData("write", func(req sdk.DataRequest) (any, error) {
		out := tryWrites("core.v1.configmaps", "default", "cm")
		out["invalidate"] = text(sdk.UI.Invalidate(""))
		_, err := sdk.K8s.Watch("core.v1.pods", "", func(sdk.WatchEvent) { reportWrites("data-watch") })
		out["watch"] = text(err)
		return out, nil
	})
}

var note = ""

// tryWrites changes an object in every way there is, and tells what came of it.
func tryWrites(gvr, ns, name string) map[string]string {
	obj := func() map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": ns}}
	}
	out := map[string]string{}
	_, err := sdk.K8s.Create(gvr, ns, obj())
	out["create"] = text(err)
	_, err = sdk.K8s.Update(gvr, ns, obj())
	out["update"] = text(err)
	_, err = sdk.K8s.Patch(gvr, ns, name, sdk.Patch{Body: map[string]any{"data": map[string]any{"a": "b"}}})
	out["patch"] = text(err)
	out["delete"] = text(sdk.K8s.Delete(gvr, ns, name))
	return out
}

func reportWrites(key string) {
	raw, _ := json.Marshal(tryWrites("core.v1.configmaps", "default", "cm"))
	_ = sdk.Storage.Set(key, string(raw))
}

func registerActions() {
	str := func(m map[string]any, key string) string { s, _ := m[key].(string); return s }
	sdk.OnAction("act-echo", func(req sdk.ActionRequest) (sdk.ActionResult, error) {
		raw, _ := json.Marshal(req)
		var data map[string]any
		_ = json.Unmarshal(raw, &data)
		return sdk.ActionResult{Message: "echoed", Data: data, Refresh: []string{"echo"}}, nil
	})
	// "do" lists what to do to the target, or to the object of that name; it
	// always says that all went well, but for "fail".
	sdk.OnAction("act-do", func(req sdk.ActionRequest) (sdk.ActionResult, error) {
		gvr, ns, name := str(req.Args, "gvr"), str(req.Args, "ns"), str(req.Args, "name")
		if t := req.Target; t != nil && name == "" {
			gvr, ns, name = t.GVR, t.Namespace, t.Name
		}
		obj := map[string]any{"apiVersion": "v1", "kind": "Thing", "metadata": map[string]any{"name": name, "namespace": ns}}
		errs := map[string]any{}
		steps, _ := req.Args["do"].([]any)
		for _, step := range steps {
			var err error
			switch step {
			case "get":
				_, err = sdk.K8s.Get(gvr, ns, name)
			case "create":
				_, err = sdk.K8s.Create(gvr, ns, obj)
			case "update":
				_, err = sdk.K8s.Update(gvr, ns, obj)
			case "delete":
				err = sdk.K8s.Delete(gvr, ns, name)
			case "patch":
				var got map[string]any
				got, err = sdk.K8s.Patch(gvr, ns, name, sdk.Patch{Type: str(req.Args, "type"), Subresource: str(req.Args, "subresource"), Body: req.Args["body"]})
				errs["patched"] = got
			case "loop":
				for {
				}
			case "trap":
				panic("guest trap")
			case "note":
				note = str(req.Args, "note")
			case "fail":
				return sdk.ActionResult{FieldErrors: map[string]string{"who": "nobody of that name"}}, errors.New("it did not work")
			}
			errs[step.(string)] = text(err)
		}
		return sdk.ActionResult{Message: "all went well", Data: errs}, nil
	})
	sdk.OnAction("act-oversize", func(sdk.ActionRequest) (sdk.ActionResult, error) {
		return sdk.ActionResult{Data: map[string]any{"blob": strings.Repeat("x", 65<<10)}}, nil
	})
	sdk.OnAction("act-flood", func(sdk.ActionRequest) (sdk.ActionResult, error) {
		for i := 0; i < 2000; i++ {
			_ = sdk.UI.Invalidate("")
			_ = sdk.UI.InvalidateArgs("echo", map[string]any{"i": i})
		}
		return sdk.ActionResult{}, nil
	})
	// It writes nothing itself: a watch that it starts does.
	sdk.OnAction("act-watch", func(sdk.ActionRequest) (sdk.ActionResult, error) {
		_, err := sdk.K8s.Watch("core.v1.pods", "", func(sdk.WatchEvent) { reportWrites("action-watch") })
		return sdk.ActionResult{}, err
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
		doWhatIsLeft()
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
