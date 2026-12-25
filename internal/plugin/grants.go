package plugin

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

// GrantLevel says how much harm a permission can do.
type GrantLevel string

const (
	LevelDanger GrantLevel = "danger"
	LevelChange GrantLevel = "change"
	LevelOther  GrantLevel = "other"
	LevelRead   GrantLevel = "read"
)

// Grant is one thing that a plugin may do. All of its words are klados' own.
type Grant struct {
	Text  string     `json:"text"`
	Level GrantLevel `json:"level"`
	// Keys are the permissions it stands for, as Consent and --allow name them.
	Keys []string `json:"keys"`
	// New: the user agreed to less before.
	New bool `json:"new,omitempty"`
	// Uses says what the plugin does with it, as far as klados can tell without
	// running it.
	Uses []string `json:"uses,omitempty"`
	// Unused are the Keys that nothing in the plugin uses.
	Unused []string `json:"unused,omitempty"`

	rank int
}

// GrantScope is where the permissions apply.
const GrantScope = "On every cluster that klados is connected to, in every namespace, with your own access:"

// clusterWide are kinds that belong to no namespace: a change is felt in all.
var clusterWide = map[string]bool{
	"core.nodes": true, "core.namespaces": true, "core.persistentvolumes": true,
	"storage.k8s.io.storageclasses": true, "storage.k8s.io.csidrivers": true, "storage.k8s.io.volumeattachments": true,
	"networking.k8s.io.ingressclasses": true, "scheduling.k8s.io.priorityclasses": true, "node.k8s.io.runtimeclasses": true,
	"apiextensions.k8s.io.customresourcedefinitions": true, "apiregistration.k8s.io.apiservices": true,
	"certificates.k8s.io.certificatesigningrequests": true, "gateway.networking.k8s.io.gatewayclasses": true,
}

// Grants says what a plugin with the permissions keys may do, the most
// dangerous first. had is what the user agreed to before.
func Grants(p *LoadedPlugin, keys, had []string) []Grant {
	uses := templateUses(p)
	program := hasWasm(p.Manifest)
	// Code may use what klados cannot see, and templates that were not loaded.
	hidden := program || p.Components() > 0 || p.UI == nil && p.Manifest.Extensions != nil && len(p.Manifest.Extensions.Ui) > 0
	var out []Grant
	add := func(rank int, level GrantLevel, text string, says []string, keys ...string) {
		g := Grant{Text: text, Level: level, Keys: keys, Uses: says, rank: rank}
		g.New = slices.ContainsFunc(keys, func(k string) bool { return !slices.Contains(had, k) })
		for _, k := range keys {
			_, verb, _ := strings.Cut(k, ":")
			if !hidden && !uses.used[k] && !uses.used[ui.AnyKind+":"+verb] {
				g.Unused = append(g.Unused, k)
			}
		}
		out = append(out, g)
	}
	kinds := map[string][]string{}
	for _, key := range keys {
		if gvr, verb, ok := strings.Cut(key, ":"); ok {
			kinds[gvr] = append(kinds[gvr], verb)
			continue
		}
		switch key {
		case KeyExec:
			add(1, LevelDanger, "Opens shells in containers and runs any command there", nil, key)
		case KeyBackgroundWrites:
			add(2, LevelDanger, "Changes clusters by itself, without you asking for it each time", nil, key)
		case KeyLogs:
			add(6, LevelOther, "Reads the logs of every container", nil, key)
		case wasiPrefix + "network":
			add(7, LevelOther, "Asks for a network connection, which klados gives to no plugin", nil, key)
		case wasiPrefix + "filesystem":
			add(8, LevelOther, "Keeps files on this computer, in a folder of its own", nil, key)
		case KeyStorage:
			add(8, LevelOther, "Keeps data on this computer, in a storage of its own", nil, key)
		case KeyMetrics:
			add(9, LevelRead, "Queries the Prometheus of the cluster", nil, key)
		case KeyEvents:
			add(11, LevelRead, "Is told when clusters connect and disconnect", nil, key)
		case wasiPrefix + "clock":
			add(12, LevelRead, "Knows the time", nil, key)
		case wasiPrefix + "env":
			add(12, LevelRead, "Is told its own name", nil, key)
		default:
			add(0, LevelDanger, fmt.Sprintf("Has the permission %q, which this klados does not know", key), nil, key)
		}
	}
	for gvr, verbs := range kinds {
		kind, group := kindName(gvr)
		secret, rights := gvr == "core.v1.secrets", group == "rbac.authorization.k8s.io"
		wide := clusterWide[strings.TrimSuffix(cmp.Or(group, "core"), ".")+"."+strings.SplitN(kind, " ", 2)[0]]
		if reads := pick(gvr, verbs, "get", "list", "watch"); len(reads) > 0 {
			if secret {
				add(0, LevelDanger, "Reads secrets, with the passwords and keys in them", nil, reads...)
			} else {
				add(10, LevelRead, "Reads "+kind, nil, reads...)
			}
		}
		writes := pick(gvr, verbs, "create", "update", "patch", "delete")
		if len(writes) == 0 {
			continue
		}
		text := writeWords(verbs) + " " + kind
		says := uses.fields[gvr]
		if program && len(pick(gvr, verbs, "update", "patch")) > 0 {
			says = append(slices.Clone(says), "its program decides which fields")
		}
		switch {
		case secret:
			add(0, LevelDanger, text, says, writes...)
		case rights:
			add(3, LevelDanger, text+": it can give anyone the rights that you have", says, writes...)
		case group == "admissionregistration.k8s.io":
			add(3, LevelDanger, text+": they see and change what everyone sends to the cluster", says, writes...)
		case wide:
			add(4, LevelDanger, text+", which belong to the whole cluster", says, writes...)
		default:
			add(5, LevelChange, text, says, writes...)
		}
	}
	slices.SortFunc(out, func(a, b Grant) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.Text, b.Text))
	})
	return out
}

// kindName is how a kind is called: "kustomizations (kustomize.toolkit.fluxcd.io)".
func kindName(key string) (name, group string) {
	g, err := resource.ParseGVR(key)
	if err != nil {
		return key, ""
	}
	if g.Group == "" {
		return g.Resource, ""
	}
	return g.Resource + " (" + g.Group + ")", g.Group
}

// pick are the keys of the verbs that are among of.
func pick(gvr string, verbs []string, of ...string) []string {
	var out []string
	for _, v := range of {
		if slices.Contains(verbs, v) {
			out = append(out, gvr+":"+v)
		}
	}
	return out
}

func writeWords(verbs []string) string {
	var words []string
	if slices.Contains(verbs, "create") {
		words = append(words, "creates")
	}
	if slices.Contains(verbs, "update") || slices.Contains(verbs, "patch") {
		words = append(words, "changes")
	}
	if slices.Contains(verbs, "delete") {
		words = append(words, "deletes")
	}
	text := strings.Join(words, ", ")
	if i := strings.LastIndex(text, ", "); i >= 0 {
		text = text[:i] + " and " + text[i+2:]
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

type usedKeys struct {
	used map[string]bool
	// fields says which fields the panels change, by kind.
	fields map[string][]string
}

// templateUses is what the plugin's templates do, of the templates that loaded.
func templateUses(p *LoadedPlugin) usedKeys {
	out := usedKeys{used: map[string]bool{}, fields: map[string][]string{}}
	// The settings are kept in the storage.
	out.used[KeyStorage] = p.Manifest.Extensions != nil && p.Manifest.Extensions.Settings != nil
	if p.UI == nil {
		return out
	}
	fields, anyField := map[string][]string{}, map[string]bool{}
	for _, t := range p.UI.Templates {
		if t.Slot == "settings" {
			out.used[KeyStorage] = true
		}
		for _, u := range t.Uses {
			if u.Permission != "" {
				out.used[u.Permission] = true
				continue
			}
			out.used[u.GVR+":"+u.Verb] = true
			fields[u.GVR] = append(fields[u.GVR], u.Fields...)
			anyField[u.GVR] = anyField[u.GVR] || u.AnyField
		}
	}
	for gvr, list := range fields {
		slices.Sort(list)
		// The names are the plugin's: they are not to fill the question.
		const most = 1000
		switch names := strings.Join(slices.Compact(list), ", "); {
		case anyField[gvr] || len(names) > most:
			out.fields[gvr] = []string{"its panels change any field"}
		case names != "":
			out.fields[gvr] = []string{"its panels change " + names}
		}
	}
	return out
}

// HasComponents tells whether the manifest names JavaScript of the plugin's own
// for klados to run in its window.
func HasComponents(m *types.ManifestV1Json) bool {
	return (&LoadedPlugin{Manifest: m}).Components() > 0
}

// Components is how many parts of the plugin are JavaScript of its own, which
// klados runs only when the user trusts it. A template takes the place of one.
func (p *LoadedPlugin) Components() int { return len(p.componentFiles()) }

// component is one of those parts: its place in the manifest, and its file.
type component struct{ pointer, file string }

func (p *LoadedPlugin) componentFiles() []component {
	e := p.Manifest.Extensions
	if e == nil {
		return nil
	}
	var out []component
	add := func(list, slot string, i int, id, gvr, file string) {
		if !replaced(p.UI, slot, id, gvr) {
			out = append(out, component{fmt.Sprintf("/extensions/%s/%d/component", list, i), file})
		}
	}
	for i, d := range e.DetailTabs {
		add("detailTabs", "detailTab", i, d.Id, d.Gvr, d.Component)
	}
	for i, c := range e.ListColumns {
		add("listColumns", "listColumn", i, c.Id, c.Gvr, c.Component)
	}
	for _, l := range []struct {
		list, slot string
		refs       []types.ComponentRef
	}{{"overviewFields", "overviewField", e.OverviewFields}, {"contextMenu", "contextMenu", e.ContextMenu}, {"headerWidgets", "headerWidget", e.HeaderWidgets}, {"statusBar", "statusBar", e.StatusBar}} {
		for i, c := range l.refs {
			gvr := ""
			if c.Gvr != nil {
				gvr = *c.Gvr
			}
			add(l.list, l.slot, i, c.Id, gvr, c.Component)
		}
	}
	for i, c := range e.Commands {
		if c.Component != nil && p.UI.Template("command", c.Id) == nil {
			out = append(out, component{fmt.Sprintf("/extensions/commands/%d/component", i), *c.Component})
		}
	}
	return out
}
