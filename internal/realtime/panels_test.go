package realtime

import (
	"reflect"
	"testing"
)

// Every input of a request separates evaluations but Host.Hidden and
// Host.Tabs. The walk is over the struct, so a field added later must be decided on here.
func TestPanelShareKeyCoversEveryInput(t *testing.T) {
	base := func() PanelRequest {
		return PanelRequest{Plugin: "p", Slot: "detailTab", TemplateID: "t", Context: "k1", Target: &PanelTarget{GVR: "core.v1.pods", Namespace: "a", Name: "b"},
			Params: []byte("{}"), Caps: RendererCaps{Model: "model/1.0", Missing: []string{"graph"}}, Host: PanelHost{Namespaces: []string{"a"}, Locale: "en"}, PluginLoad: 1}
	}
	if base().ShareKey() != base().ShareKey() {
		t.Fatal("equal requests have different keys")
	}
	seen := map[string]string{base().ShareKey(): "the base"}
	fields := 0
	var walk func(path string, get func(*PanelRequest) reflect.Value)
	walk = func(path string, get func(*PanelRequest) reflect.Value) {
		r := base()
		v := get(&r)
		if v.Kind() == reflect.Struct {
			for i := range v.NumField() {
				walk(path+"."+v.Type().Field(i).Name, func(r *PanelRequest) reflect.Value { return reflect.Indirect(get(r)).Field(i) })
			}
			return
		}
		if v.Kind() == reflect.Pointer {
			walk(path, func(r *PanelRequest) reflect.Value { return get(r).Elem() })
			return
		}
		fields++
		switch v.Kind() {
		case reflect.String:
			v.SetString(v.String() + "x")
		case reflect.Uint64:
			v.SetUint(v.Uint() + 1)
		case reflect.Bool:
			v.SetBool(!v.Bool())
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.String {
				v.Set(reflect.Append(v, reflect.ValueOf("x")))
			} else {
				v.Set(reflect.ValueOf([]byte(`{"a":1}`)))
			}
		case reflect.Map:
			v.Set(reflect.MakeMap(v.Type()))
			v.SetMapIndex(reflect.ValueOf("b0"), reflect.Zero(v.Type().Elem()))
		default:
			t.Fatalf("%s: no way to change a %s", path, v.Kind())
		}
		key := r.ShareKey()
		if other, ok := seen[key]; ok != (path == ".Host.Hidden" || path == ".Host.Tabs" || path == ".Host.Tables") {
			t.Errorf("%s: shares its key with %q: %t", path, other, ok)
		}
		seen[key] = path
	}
	walk("", func(r *PanelRequest) reflect.Value { return reflect.ValueOf(r).Elem() })
	if fields != 16 {
		t.Errorf("%d fields checked", fields)
	}
	none := base()
	none.Target = nil
	if _, ok := seen[none.ShareKey()]; ok {
		t.Error("a request without a target shares a key")
	}
}
