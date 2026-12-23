package inproc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

type exported struct {
	backend.Exported
	err error
}

func (c *client) export(gvr string, q backend.Query, format string, choose func(context.Context, string) (string, error)) exported {
	c.t.Helper()
	var got *exported
	c.Export(c.t.Context(), c.id("a"), gvr, q, format, choose, func(done backend.Exported, err error) { got = &exported{done, err} })
	c.Until(c.t, "the export", func() bool { return got != nil })
	return *got
}

func TestExport_WhatTheFilterFindsInItsOrder(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	c.Activate(c.id("a"))
	path := filepath.Join(t.TempDir(), "pods.json")
	offered := ""
	got := c.export(synthetic.GVRPods, backend.Query{Namespaces: []string{"ns-001"}, Sort: realtime.Sort{ColumnID: "Name"}}, "json", func(_ context.Context, name string) (string, error) {
		offered = name
		return path, nil
	})
	testza.AssertNoError(t, got.err)
	testza.AssertEqual(t, path, got.Path)
	testza.AssertTrue(t, strings.HasPrefix(offered, "core.v1.pods-") && strings.HasSuffix(offered, ".json"), offered)
	text, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	var pods []struct {
		Metadata struct{ Name, Namespace string }
	}
	testza.AssertNoError(t, json.Unmarshal(text, &pods))
	testza.AssertLen(t, pods, 10)
	testza.AssertEqual(t, "pod-0000001", pods[0].Metadata.Name)
	testza.AssertEqual(t, "ns-001", pods[9].Metadata.Namespace)
}

func TestExport_NoValueOfASecret(t *testing.T) {
	clusters := two()
	a := clusters["a"]
	a.Count[synthetic.GVRSecrets] = 3
	c := start(t, uitest.New(t, clusters))
	c.connected("a")
	c.Activate(c.id("a"))
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	got := c.export(synthetic.GVRSecrets, backend.Query{}, "yaml", func(context.Context, string) (string, error) { return path, nil })
	testza.AssertNoError(t, got.err)
	testza.AssertEqual(t, 3, got.Redacted)
	text, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 3, strings.Count(string(text), "kind: Secret"))
	yaml := ""
	c.ReadYAML(t.Context(), realtime.ObjectRef{Context: string(c.id("a")), GVR: synthetic.GVRSecrets, Namespace: "ns-000", Name: "secret-0000000"}, false, func(y backend.YAML, err error) {
		testza.AssertNoError(t, err)
		yaml = y.Text
	})
	c.Until(t, "a secret", func() bool { return yaml != "" })
	_, after, _ := strings.Cut(yaml, "tls.key: ")
	value, _, _ := strings.Cut(after, "\n")
	testza.AssertGreater(t, len(value), 10, yaml)
	testza.AssertTrue(t, strings.Contains(string(text), `tls.key: ""`), "its keys are there")
	testza.AssertFalse(t, strings.Contains(string(text), value), "its values are not")
}

func TestExport_NowhereAndFailing(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	c.Activate(c.id("a"))
	testza.AssertEqual(t, exported{}, c.export(synthetic.GVRPods, backend.Query{}, "yaml", func(context.Context, string) (string, error) { return "", nil }))
	broken := errors.New("the dialog broke")
	testza.AssertEqual(t, exported{err: broken}, c.export(synthetic.GVRPods, backend.Query{}, "yaml", func(context.Context, string) (string, error) { return "", broken }))
	missing := filepath.Join(t.TempDir(), "no", "such", "folder")
	testza.AssertTrue(t, os.IsNotExist(c.export(synthetic.GVRPods, backend.Query{}, "yaml", func(context.Context, string) (string, error) { return missing, nil }).err))
	got := c.export("core.v1.pods", backend.Query{Filter: realtime.Filter{CEL: "("}}, "yaml", func(context.Context, string) (string, error) {
		t.Error("asked where to save what there is none of")
		return "", nil
	})
	testza.AssertNotNil(t, got.err)
}
