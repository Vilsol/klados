package gallery

import (
	"fmt"
	"slices"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/list"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	core "github.com/Vilsol/klados/internal/ui/list"
)

var podColumns = realtime.NewColumnSet(1, []string{core.NameID, core.NameID + ":health", "containers", "status", "cpu"})

// pod is a row of a list. containers are a letter each, i for an init container that is
// done, h for a healthy one, c for one that crashes and e for an ephemeral one.
func pod(name, health, containers, status, cpu string) *realtime.Record {
	parts := ""
	for i, c := range containers {
		is := map[rune][2]string{'i': {"init", "completed"}, 'h': {"main", "healthy"}, 'c': {"main", "crashloop"}, 'e': {"ephemeral", "healthy"}}[c]
		parts += fmt.Sprintf(`,{"name":"c%d","group":%q,"state":%q}`, i, is[0], is[1])
	}
	return &realtime.Record{
		UID: name, Namespace: "shop", Name: name, Version: 1, Columns: podColumns, Cells: []realtime.Cell{
			realtime.StringCell(name), realtime.JSONCell(fmt.Appendf(nil, `{"level":%q}`, health)), realtime.JSONCell(fmt.Appendf(nil, `{"containers":[%s]}`, parts[1:])),
			realtime.StringCell(status), realtime.StringCell(cpu),
		},
	}
}

// pods are the rows of a list, which stay whatever it is sorted and filtered by.
type pods []*realtime.Record

func (p pods) Window(r realtime.WindowRequest) realtime.WindowResult {
	out := realtime.WindowResult{Version: 1, Total: len(p), Offset: min(max(r.Offset, 0), len(p))}
	for _, a := range r.Anchors {
		if i := slices.IndexFunc(p, func(r *realtime.Record) bool { return r.UID == a.UID }); i >= 0 {
			out.Offset, out.AnchorUID = max(i-a.Pos, 0), a.UID
			break
		}
	}
	out.Records = p[out.Offset:min(out.Offset+max(r.Limit, 0), len(p))]
	return out
}

func (p pods) Keys(offset, limit int) (keys []realtime.ObjectKey, total int, version uint64) {
	if limit <= 0 {
		limit = len(p)
	}
	for _, r := range p.Window(realtime.WindowRequest{Offset: offset, Limit: limit}).Records {
		keys = append(keys, realtime.ObjectKey{UID: r.UID, Namespace: r.Namespace, Name: r.Name})
	}
	return keys, len(p), 1
}

func (pods) Status() realtime.Status { return realtime.Status{State: realtime.StateLive} }

var shop = pods{
	pod("cart-6d5f8", "healthy", "ihh", "Running", "35%"),
	pod("checkout-9b2c", "progressing", "ihe", "Pending", "80%"),
	pod("payment-7f4d", "unhealthy", "hc", "CrashLoopBackOff", "5%"),
	pod("search-5c9d", "healthy", "h", "Running", "60%"),
}

// column is one as wide as that at the usual text size.
func column(id, title string, is resource.RenderType, width float32) core.Column {
	return core.Column{ID: id, Title: title, Type: is, Width: width}
}

// rows is a list of pods, the second of which is chosen and the third ticked, where its
// rows can be.
func rows(at Stand, name string, height *look.Length, picking core.Picking, of pods, columns ...core.Column) *list.List {
	l := keep(at, name, func() (*list.List, func()) {
		columns = append([]core.Column{column(core.NameID, "Name", resource.RenderText, 135)}, columns...)
		t := core.New(core.Options{Layout: core.Layout{Shown: columns, Sort: realtime.Sort{ColumnID: core.NameID}}, RowHeight: height.Px(), Picking: picking})
		l := list.New(t, list.Options{ID: id + name, Label: "Pods", OnColumns: nothing, Facets: func(_ []realtime.FacetRequest, say func([]realtime.FacetResult)) {
			say([]realtime.FacetResult{{Values: []realtime.FacetValue{{Value: "shop", Count: 4}, {Value: "monitoring", Count: 2}}}})
		}})
		t.SetSource(of)
		l.Changed(at.Window)
		if picking == core.PickMany {
			t.Pick(2)
			t.Select(1)
		}
		return l, l.Close
	})
	if px := height.Px(); l.T.RowHeight() != px {
		l.T.SetRowHeight(px)
	}
	return l
}

func init() {
	containers := column("containers", "Containers", resource.RenderContainers, 100)
	Register("list", func(at Stand) []Demo {
		more := []core.Column{containers, column("status", "Status", resource.RenderBadge, 130), column("cpu", "CPU", resource.RenderProgress, 100)}
		return []Demo{
			{"The second row is chosen, the third ticked", wide(at.Width, rows(at, "list", look.ListRow, core.PickMany, shop, more...).InPage(at.Window, len(shop)))},
			{"Compact rows", wide(at.Width, rows(at, "compact", look.ListRowCompact, core.PickMany, shop[:3], more...).InPage(at.Window, 3))},
		}
	})
	Register("filter", func(at Stand) []Demo {
		return []Demo{{"With two words, and what could come next", keep(at, "filter", func() (*list.List, func()) {
			l := rows(at, "filtered", look.ListRow, core.PickNone, shop)
			l.T.SetFilter("ns:shop label:app=cart ")
			return l, nil
		}).FilterInPage(at.Window, min(at.Width, look.Px(400)))}}
	})
	Register("square", func(at Stand) []Demo {
		l := rows(at, "squares", look.ListRow, core.PickNone, pods{pod("checkout-9b2c", "healthy", "iihhe", "", ""), pod("payment-7f4d", "unhealthy", "hc", "", "")}, containers)
		return []Demo{
			{"In a list: init containers, the main ones and an ephemeral one", wide(min(at.Width, look.Px(360)), gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: l.Height(2), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{l.Rows(at.Window)},
			}))},
			{"On a page", page(at, "page", 200, `{"t":"fields","k":"0","layout":"stack","items":[{"label":"Containers","value":{"t":"chips","variant":"square","items":[
				{"text":"setup","tone":"neutral"},{"text":"web","tone":"ok"},{"text":"proxy","tone":"error"}]}}]}`)},
		}
	})
}
