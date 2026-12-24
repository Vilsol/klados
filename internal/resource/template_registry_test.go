package resource_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/klados/internal/resource"
)

func TestTemplateRegistry_RegisterAndGet(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	tmpl := resource.Template{GVR: "core.v1.pods", Name: "Basic Pod", Source: "builtin", Content: "apiVersion: v1\nkind: Pod\n"}
	reg.Register(tmpl)

	got := reg.GetTemplates("core.v1.pods")
	testza.AssertLen(t, got, 1)
	testza.AssertEqual(t, "Basic Pod", got[0].Name)
	testza.AssertEqual(t, "builtin", got[0].Source)
}

func TestTemplateRegistry_GetReturnsEmpty(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	got := reg.GetTemplates("apps.v1.deployments")
	testza.AssertLen(t, got, 0)
}

func TestTemplateRegistry_Plugin_RegisterAndGet(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	tmpl := resource.Template{GVR: "apps.v1.deployments", Name: "Plugin Deploy", Source: "plugin:istio"}
	reg.RegisterPlugin("istio", tmpl)

	got := reg.GetTemplates("apps.v1.deployments")
	testza.AssertLen(t, got, 1)
	testza.AssertEqual(t, "plugin:istio", got[0].Source)
}

func TestTemplateRegistry_Plugin_UnregisterRemovesOnly(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	reg.Register(resource.Template{GVR: "apps.v1.deployments", Name: "Builtin", Source: "builtin"})
	reg.RegisterPlugin("istio", resource.Template{GVR: "apps.v1.deployments", Name: "Istio", Source: "plugin:istio"})
	reg.RegisterPlugin("other", resource.Template{GVR: "apps.v1.deployments", Name: "Other", Source: "plugin:other"})

	reg.UnregisterPlugin("istio")

	got := reg.GetTemplates("apps.v1.deployments")
	testza.AssertLen(t, got, 2)
	for _, t2 := range got {
		testza.AssertNotEqual(t, "Istio", t2.Name)
	}
}

func TestBuiltinTemplates_AllParseable(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	err := resource.LoadBuiltinTemplates(reg)
	testza.AssertNoError(t, err)

	gvrs := reg.GetAllGVRs()
	testza.AssertTrue(t, len(gvrs) >= 20, "expected at least 20 GVRs from builtin templates")
}

func TestSchemaTemplate(t *testing.T) {
	tmpl, err := resource.SchemaTemplate("core.v1.pods", "Pod", true)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "apiVersion: v1\nkind: Pod\nmetadata:\n    name: \"\"\nspec: {}", tmpl.Content)

	for gvr, kind := range map[string]string{"a.io.v1.widgets": "Widget", "a.io.v1.proxies": "Proxy", "a.io.v1.ingresses": "Ingress", "a.io.v1.boxes": "Box"} {
		tmpl, err := resource.SchemaTemplate(gvr, "", false)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "apiVersion: a.io/v1\nkind: "+kind+"\nmetadata:\n    name: \"\"", tmpl.Content)
	}
}

func TestTemplateRegistry_PluginRegisterUnregister_RoundTrip(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	reg.RegisterPlugin("istio", resource.Template{
		GVR:     "networking.istio.io.v1.virtualservices",
		Name:    "VirtualService",
		Source:  "plugin:istio",
		Content: "apiVersion: networking.istio.io/v1\nkind: VirtualService\n",
	})

	got := reg.GetTemplates("networking.istio.io.v1.virtualservices")
	testza.AssertLen(t, got, 1)
	testza.AssertEqual(t, "plugin:istio", got[0].Source)

	reg.UnregisterPlugin("istio")
	got = reg.GetTemplates("networking.istio.io.v1.virtualservices")
	testza.AssertLen(t, got, 0)
}

func TestTemplateRegistry_GetAllGVRs(t *testing.T) {
	reg := resource.NewTemplateRegistry()
	reg.Register(resource.Template{GVR: "core.v1.pods", Name: "Pod", Source: "builtin"})
	reg.Register(resource.Template{GVR: "apps.v1.deployments", Name: "Deploy", Source: "builtin"})
	reg.RegisterPlugin("istio", resource.Template{GVR: "networking.istio.io.v1.virtualservices", Name: "VS", Source: "plugin:istio"})

	gvrs := reg.GetAllGVRs()
	testza.AssertContains(t, gvrs, "core.v1.pods")
	testza.AssertContains(t, gvrs, "apps.v1.deployments")
	testza.AssertContains(t, gvrs, "networking.istio.io.v1.virtualservices")
}
