package ui

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const slotsManifest = `{"schemaVersion": 1, "name": "slots", "version": "1.0.0", "displayName": "Slots", "minHostVersion": "0.1.0",
	"permissions": {"resources": [{"group": "", "version": "v1", "resource": "nodes", "verbs": ["get", "list", "watch", "patch"]}]}, "extensions": {"ui": ["ui/"]}}`

// What a frontend shows of each template before a panel is open for it.
func TestSlotsOfTemplates(t *testing.T) {
	head := func(slot, id, rest string) string {
		return "schema: ui/1.0\nslot: " + slot + "\nid: " + id + "\ngvr: core.v1.nodes\n" + rest
	}
	files := map[string]string{
		"ui/a.yaml": head("detailTab", "plain", "label: Plain\nicon: tag\norder: 250\nblocks: [{text: hi}]\n"),
		"ui/b.yaml": head("detailTab", "when", "label: Sometimes\nwhen: has(spec.taints)\nblocks: [{text: hi}]\n"),
		"ui/c.yaml": head("overviewField", "named", "label: \"Taints of ${metadata.name}\"\nvalue: {text: metadata.name}\n"),
		"ui/d.yaml": head("contextMenu", "menu", "group: Tools\naction: {label: \"Costs $${5}\", icon: copy, copy: metadata.name}\n"),
		"ui/e.yaml": head("objectAction", "cordon", "action: {label: Cordon, when: \"!spec.?unschedulable.orValue(false)\", patch: {body: \"{'spec': {'unschedulable': true}}\"}}\n"),
		"ui/f.yaml": head("contextMenu", "many", "actions: [{label: One, copy: metadata.name}]\n"),
		"ui/g.yaml": head("listColumn", "taints", "label: Taints\nwidth: s\nhidden: true\nvalue: {badge: \"string(size(spec.taints))\", tooltip: metadata.name}\nsortBy: size(spec.taints)\n"),
		"ui/h.yaml": head("listColumn", "cpu", "value: {quantity: status.capacity.cpu}\n"),
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, slotsManifest))
	testza.AssertEqual(t, 0, set.Errors(), Format(set.Problems))
	got, err := json.Marshal(set.Slots)
	testza.AssertNoError(t, err)
	want := `[
		{"slot":"detailTab","id":"plain","gvr":"core.v1.nodes","label":"Plain","icon":"tag","order":250},
		{"slot":"detailTab","id":"when","gvr":"core.v1.nodes","label":"Sometimes","order":100,"depends":true},
		{"slot":"overviewField","id":"named","gvr":"core.v1.nodes","order":100,"depends":true},
		{"slot":"contextMenu","id":"menu","gvr":"core.v1.nodes","label":"Costs ${5}","icon":"copy","order":100,"group":"Tools"},
		{"slot":"objectAction","id":"cordon","gvr":"core.v1.nodes","label":"Cordon","order":100,"depends":true},
		{"slot":"contextMenu","id":"many","gvr":"core.v1.nodes","label":"Many","order":100},
		{"slot":"listColumn","id":"taints","gvr":"core.v1.nodes","label":"Taints","order":100,"column":{
			"id":"taints","label":"Taints","align":"start","width":"s","hidden":true,"sortable":true,"sort":"cel:size(spec.taints)",
			"cell":{"t":"badge","main":"badge","parts":{"badge":"cel:string(size(spec.taints))","tone":"cel:toneOf(string(size(spec.taints)))","tooltip":"cel:metadata.name"},"options":{"empty":"—","variant":"pill"}}}},
		{"slot":"listColumn","id":"cpu","gvr":"core.v1.nodes","label":"Cpu","order":100,"column":{
			"id":"cpu","label":"Cpu","align":"end","width":"auto","sortable":true,"sort":"cel:cores(status.capacity.cpu)",
			"cell":{"t":"quantity","main":"quantity","parts":{"quantity":"cel:status.capacity.cpu"},"options":{"empty":"—","unit":"auto"}}}}]`
	var a, b any
	testza.AssertNoError(t, json.Unmarshal(got, &a))
	testza.AssertNoError(t, json.Unmarshal([]byte(want), &b))
	if !reflect.DeepEqual(a, b) {
		t.Errorf("got %s", got)
	}
}
