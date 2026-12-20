package gogui

import (
	"fmt"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

func (s *Shell) builtinPage(r shell.Route) Page {
	switch r.Kind {
	case shell.RouteHome:
		return viewPage(s.homePage)
	case shell.RouteCluster:
		return viewPage(func(w *gui.Window) gui.View { return s.clusterPage(w, r.Context) })
	case shell.RouteSettings:
		return viewPage(s.settingsPage)
	}
	return viewPage(func(*gui.Window) gui.View {
		return s.pageFrame(s.App.TabTitle(r), r.Path(), s.muted("This page is not part of the shell spike.", s.fs(0)))
	})
}

func (s *Shell) pageFrame(title, sub string, body ...gui.View) gui.View {
	head := []gui.View{s.bold(title, s.C.Fg, s.fs(7))}
	if sub != "" {
		head = append(head, s.muted(sub, s.fs(-1)))
	}
	return gui.Column(gui.ContainerCfg{
		ID:         "page-" + title,
		Sizing:     gui.FillFill,
		Scrollable: true,
		Padding:    gui.PadAll(20),
		Spacing:    gui.SpacingMedium,
		Content:    append(head, body...),
	})
}

// homePage is the cluster list (ClusterList.svelte).
func (s *Shell) homePage(w *gui.Window) gui.View {
	a := s.App
	cards := []gui.View{}
	for _, c := range a.Contexts {
		st := a.Conn(c.ID)
		id := c.ID
		cards = append(cards, gui.Row(gui.ContainerCfg{
			ID:           "ctx-" + id,
			Sizing:       gui.FillFit,
			Color:        s.C.Surface,
			ColorBorder:  s.C.Border,
			SizeBorder:   gui.BorderPx(1),
			Radius:       gui.RadiusPx(6),
			Padding:      gui.PadAll(12),
			Spacing:      gui.SpacingMedium,
			VAlign:       gui.VAlignMiddle,
			Focusable:    true,
			ClickOnEnter: true,
			ClickOnSpace: true,
			Hover:        gui.HoverStyle{Color: s.C.SurfaceHover, Cursor: gui.CursorPointingHand},
			A11YRole:     gui.AccessRoleButton,
			A11YCfg:      gui.A11YCfg{A11YLabel: "Open " + c.DisplayName, A11YDescription: st.State.String()},
			OnClick: func(ctx gui.EventCtx) {
				a.Navigate(shell.Route{Kind: shell.RouteCluster, Context: id})
				ctx.Consume()
			},
			Content: []gui.View{
				s.dot(st.State),
				gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(2), Content: []gui.View{
					s.bold(c.DisplayName, s.C.Fg, s.fs(1)),
					s.muted(fmt.Sprintf("cluster %s · user %s · %s · id %s", c.Cluster, c.User, c.SourcePath, c.ID), s.fs(-2)),
				}}),
				s.muted(st.State.String(), s.fs(-1)),
			},
		}))
	}
	return s.pageFrame("Clusters", fmt.Sprintf("%d contexts from the kubeconfigs", len(a.Contexts)), cards...)
}

func (s *Shell) clusterPage(w *gui.Window, ctx string) gui.View {
	a := s.App
	c := a.Conn(ctx)
	info, _ := a.Context(ctx)
	rows := []gui.View{
		s.kv("Context", info.DisplayName), s.kv("Id", info.ID), s.kv("Cluster", info.Cluster),
		s.kv("Kubeconfig", info.SourcePath), s.kv("Connection", c.State.String()),
	}
	switch c.State {
	case shell.Connected:
		n := 0
		for _, g := range c.Sidebar {
			n += len(g.Items)
		}
		rows = append(rows, s.kv("Namespaces", strconv.Itoa(len(c.Namespaces))), s.kv("Kinds in the sidebar", strconv.Itoa(n)),
			s.kv("Kinds known", strconv.Itoa(len(c.Kinds))))
		links := []gui.View{}
		for _, gvr := range []string{"core.v1.pods", "apps.v1.deployments", "core.v1.namespaces", "core.v1.nodes"} {
			r := shell.Route{Kind: shell.RouteList, Context: ctx, GVR: gvr}
			links = append(links, s.button("ov-"+gvr, a.KindOf(ctx, gvr).Title(), "Open "+gvr, func() { a.Navigate(r) }))
		}
		rows = append(rows, gui.Row(gui.ContainerCfg{Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: links}))
	case shell.ConnError:
		rows = append(rows, gui.Text(gui.TextCfg{Text: c.Err, TextStyle: s.style(s.C.Destructive, s.fs(0)), Mode: gui.TextModeWrap}),
			s.button("ov-retry", "Retry", "Connect again", func() { a.Activate(ctx) }))
	}
	return s.pageFrame(a.Label(ctx), "Cluster overview", rows...)
}

func (s *Shell) kv(k, v string) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Content: []gui.View{
		gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 180, Padding: gui.PaddingNone, Content: []gui.View{s.muted(k, s.fs(0))}}),
		s.text(v, s.C.Fg, s.fs(0)),
	}})
}

// settingsPage draws the core's settings fields with go-gui's controls,
// bound to config.json through App.SetField.
func (s *Shell) settingsPage(w *gui.Window) gui.View {
	a := s.App
	sections := map[string][]gui.View{}
	order := []string{}
	for _, f := range a.SettingsFields() {
		if _, ok := sections[f.Section]; !ok {
			order = append(order, f.Section)
		}
		sections[f.Section] = append(sections[f.Section], s.field(w, f))
	}
	body := []gui.View{}
	for _, sec := range order {
		body = append(body, s.bold(sec, s.C.Fg, s.fs(3)))
		body = append(body, sections[sec]...)
	}
	body = append(body, s.bold("Dialogs", s.C.Fg, s.fs(3)), gui.Row(gui.ContainerCfg{Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: []gui.View{
		s.button("set-confirm", "Typed confirmation…", "A destructive confirmation that needs the name typed", func() {
			a.AskConfirm(shell.Confirm{Title: "Delete namespace team-a", Body: "Deletes namespace team-a in cluster " + a.Label(a.Active) + " and everything in it. This cannot be undone. (The spike deletes nothing.)",
				Typed: "team-a", Action: "Delete", Destructive: true, Run: func() { a.Toast(shell.ToastSuccess, "Confirmed (nothing was deleted)", "") }})
		}),
		s.button("set-plainconfirm", "Plain confirmation…", "A confirmation without typing", func() {
			a.AskConfirm(shell.Confirm{Title: "Restart deployment", Body: "Restarts web in team-a. (The spike restarts nothing.)", Action: "Restart",
				Run: func() { a.Toast(shell.ToastInfo, "Confirmed", "") }})
		}),
		s.button("set-toast", "Error toast", "Show an error toast", func() { a.Toast(shell.ToastError, "Something failed", "details: the spike made this one up") }),
	}}))
	return s.pageFrame("Settings", "Saved to config.json as you change them", body...)
}

func (s *Shell) field(w *gui.Window, f shell.Field) gui.View {
	a := s.App
	cur := f.Get(a.Prefs)
	id := "set-" + f.ID
	set := func(v string) {
		if err := a.SetField(f, v); err != nil {
			s.fieldErr[f.ID] = err.Error()
		} else {
			delete(s.fieldErr, f.ID)
		}
	}
	var ctl gui.View
	label := gui.A11YCfg{A11YLabel: f.Label, A11YDescription: f.Help}
	switch f.Kind {
	case shell.FieldText:
		s.TextField(id)
		ctl = gui.Input(gui.InputCfg{ID: id, Text: cur, Width: 320, A11YCfg: label,
			OnTextCommit: func(t string, _ gui.InputCommitReason, ctx gui.EventCtx) { set(t) }})
	case shell.FieldNumber:
		s.TextField(id)
		v, _ := strconv.ParseFloat(cur, 64)
		ctl = gui.NumericInput(gui.NumericInputCfg{ID: id, Value: gui.Some(v), Min: gui.Some(float64(f.Min)), Max: gui.Some(float64(f.Max)),
			Width: 160, A11YCfg: label,
			OnValueCommit: func(v gui.Opt[float64], text string, ctx gui.EventCtx) {
				if x, ok := v.Value(); ok {
					set(strconv.Itoa(int(x)))
				} else {
					set(text)
				}
			}})
	case shell.FieldToggle:
		ctl = gui.Switch(gui.SwitchCfg{ID: id, Selected: cur == "true", A11YCfg: label,
			OnClick: func(ctx gui.EventCtx) { set(strconv.FormatBool(cur != "true")) }})
	case shell.FieldSelect:
		opts := make([]gui.SelectOption, len(f.Options))
		for i, o := range f.Options {
			opts[i] = gui.SelectOption{Label: o.Label, Value: o.Value}
		}
		ctl = gui.Select(gui.SelectCfg{ID: id, Options: opts, Selected: []string{cur}, MinWidth: 240, A11YCfg: label,
			OnSelect: func(v []string, ctx gui.EventCtx) {
				if len(v) > 0 {
					set(v[0])
				}
			}})
	case shell.FieldRadio:
		opts := make([]gui.RadioOption, len(f.Options))
		for i, o := range f.Options {
			opts[i] = gui.RadioOption{Label: o.Label, Value: o.Value}
		}
		ctl = gui.RadioButtonGroupColumn(gui.RadioButtonGroupCfg{ID: id, Options: opts, Value: cur, A11YCfg: label,
			OnSelect: func(v string, ctx gui.EventCtx) { set(v) }})
	case shell.FieldSlider:
		v, _ := strconv.Atoi(cur)
		if v == 0 {
			v = 13
		}
		ctl = gui.Row(gui.ContainerCfg{Padding: gui.PaddingNone, Spacing: gui.SpacingMedium, VAlign: gui.VAlignMiddle, Content: []gui.View{
			gui.Slider(gui.SliderCfg{ID: id, Value: float32(v), Min: float32(f.Min), Max: float32(f.Max), Step: float32(f.Step), Width: 240,
				RoundValue: true, A11YCfg: label,
				OnChange: func(x float32, ctx gui.EventCtx) {
					if n := int(x + 0.5); n != v {
						set(strconv.Itoa(n))
					}
				}}),
			s.text(strconv.Itoa(v)+" px", s.C.Muted, s.fs(-1)),
		}})
	case shell.FieldSegmented:
		opts := make([]gui.SegmentOption, len(f.Options))
		for i, o := range f.Options {
			opts[i] = gui.SegmentOption{Label: o.Label, Value: o.Value}
		}
		ctl = gui.SegmentedControl(gui.SegmentedControlCfg{ID: id, Options: opts, Value: cur, A11YCfg: label,
			OnSelect: func(v string, ctx gui.EventCtx) { set(v) }})
	}
	right := []gui.View{ctl}
	if e := s.fieldErr[f.ID]; e != "" {
		right = append(right, s.text(e, s.C.Destructive, s.fs(-1)))
	}
	if f.Help != "" {
		right = append(right, s.muted(f.Help, s.fs(-2)))
	}
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(4, 0, 4, 0), Content: []gui.View{
		gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 220, Padding: gui.NewPadding(4, 0, 0, 0), Content: []gui.View{s.text(f.Label, s.C.Fg, s.fs(0))}}),
		gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(4), Content: right}),
	}})
}
