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

// The slots that are about no object: what the sidebar, the palette and the
// pages show before, or without, a panel.
func TestSlotsOfTheWindow(t *testing.T) {
	head := func(slot, id, rest string) string {
		return "schema: ui/1.0\nslot: " + slot + "\nid: " + id + "\n" + rest
	}
	files := map[string]string{
		"ui/a.yaml": head("page", "overview", "label: Node overview\nicon: gauge\nblocks: [{text: hi}]\n"),
		"ui/b.yaml": head("page", "of", "label: \"Of ${params.name}\"\nblocks: [{text: hi}]\n"),
		"ui/c.yaml": head("sidebarEntry", "plain", "entry: {category: Fleet, label: Overview, icon: gauge, to: {page: overview}}\n"),
		"ui/d.yaml": head("sidebarEntry", "counted", "order: 5\nviews: {nodes: {gvr: core.v1.nodes}}\nentry: {category: Fleet, label: Nodes, to: {gvr: core.v1.nodes}, badge: {number: views.nodes.count}}\n"),
		"ui/e.yaml": head("sidebarEntry", "named", "entry: {category: Fleet, label: \"In ${host.cluster.name}\", to: {page: overview}}\n"),
		"ui/f.yaml": head("command", "report", "keywords: [taint, drain]\naction: {label: Taint report, icon: list, navigate: {to: page, page: overview}}\n"),
		"ui/g.yaml": head("command", "check", "gvr: core.v1.nodes\ntarget: picker\naction: {label: Check a node, copy: metadata.name}\n"),
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, slotsManifest))
	testza.AssertEqual(t, 0, set.Errors(), Format(set.Problems))
	got, err := json.Marshal(set.Slots)
	testza.AssertNoError(t, err)
	want := `[
		{"slot":"page","id":"overview","label":"Node overview","icon":"gauge","order":100},
		{"slot":"page","id":"of","order":100,"depends":true},
		{"slot":"sidebarEntry","id":"plain","label":"Overview","icon":"gauge","order":100,"group":"Fleet","to":{"page":"overview"}},
		{"slot":"sidebarEntry","id":"counted","label":"Nodes","order":5,"group":"Fleet","to":{"gvr":"core.v1.nodes"},"badge":true},
		{"slot":"sidebarEntry","id":"named","order":100,"group":"Fleet","to":{"page":"overview"},"depends":true},
		{"slot":"command","id":"report","label":"Taint report","icon":"list","order":100,"keywords":["taint","drain"]},
		{"slot":"command","id":"check","gvr":"core.v1.nodes","label":"Check a node","order":100,"picker":true}]`
	var a, b any
	testza.AssertNoError(t, json.Unmarshal(got, &a))
	testza.AssertNoError(t, json.Unmarshal([]byte(want), &b))
	if !reflect.DeepEqual(a, b) {
		t.Errorf("got %s", got)
	}
}
