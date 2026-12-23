package inproc

import (
	"context"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestPartOf(t *testing.T) {
	const config = `{"kind":"ConfigMap","metadata":{"name":"app","managedFields":[{}]},"data":{"b":"2","a":"x: 1"},"binaryData":{"icon.png":"AAEC"}}`
	const secret = `{"kind":"Secret","metadata":{"name":"s","annotations":{"kubectl.kubernetes.io/last-applied-configuration":"{pw}","a":"b"}},"data":{"pw":"cHc="}}`
	for _, c := range []struct {
		name, object, gvr, path string
		want                    backend.Part
	}{
		{"all", config, "core.v1.configmaps", "", backend.Part{Found: true, Language: "yaml", Text: "binaryData:\n  icon.png: AAEC\ndata:\n  a: 'x: 1'\n  b: \"2\"\nkind: ConfigMap\nmetadata:\n  name: app\n"}},
		{"a string", config, "core.v1.configmaps", "data.a", backend.Part{Found: true, Language: "text", Text: "x: 1"}},
		{"bytes", config, "core.v1.configmaps", "binaryData['icon.png']", backend.Part{Found: true, Language: "base64", Text: "AAEC"}},
		{"nothing there", config, "core.v1.configmaps", "data.c", backend.Part{}},
		{"a secret", secret, "core.v1.secrets", "", backend.Part{Found: true, Hidden: true, Language: "yaml", Text: "data:\n  pw: (hidden)\nkind: Secret\nmetadata:\n  annotations:\n    a: b\n  name: s\n"}},
		{"a value of one", secret, "core.v1.secrets", "data.pw", backend.Part{Found: true, Hidden: true, Language: "text", Text: "(hidden)"}},
	} {
		got, err := PartOf([]byte(c.object), c.gvr, c.path)
		testza.AssertNoError(t, err, c.name)
		testza.AssertEqual(t, c.want, got, c.name)
	}

	_, err := PartOf([]byte(config), "core.v1.configmaps", "data[x]")
	testza.AssertNotNil(t, err)
	got, err := PartOf([]byte(`{"data":{"a":"`+strings.Repeat("ä", ui.MaxCodeBytes)+`"}}`), "core.v1.configmaps", "data.a")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, got.Truncated && len(got.Text) == ui.MaxCodeBytes)
}

func TestReadPart(t *testing.T) {
	c := start(t, uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)}))
	c.connected("a")
	ref, asked := c.nth(synthetic.GVRPods, 1), false
	var got backend.Part
	read := func(ref realtime.ObjectRef) (err error) {
		asked = false
		c.ReadPart(context.Background(), ref, "metadata.name", func(p backend.Part, e error) { got, err, asked = p, e, true })
		c.Until(t, "an answer", func() bool { return asked })
		return err
	}
	testza.AssertNoError(t, read(ref))
	testza.AssertEqual(t, backend.Part{Found: true, Language: "text", Text: ref.Name}, got)
	ref.Name = "none"
	testza.AssertNotNil(t, read(ref))
	testza.AssertEqual(t, 0, len(c.m.Clusters["a"].Writes()))
}
