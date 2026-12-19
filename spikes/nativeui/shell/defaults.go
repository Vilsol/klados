package shell

func chords(s ...string) []Chord {
	out := make([]Chord, 0, len(s))
	for _, x := range s {
		c, err := ParseChord(x)
		if err != nil {
			panic(err)
		}
		out = append(out, c)
	}
	return out
}

func call(fn *func()) func() {
	return func() {
		if *fn != nil {
			(*fn)()
		}
	}
}

// RegisterDefaults adds the app's commands (App.svelte's shortcuts, plus
// the tab, panel and navigation ones a native shell needs) and the
// palette's dynamic sources: every kind of the active cluster, the other
// contexts, the open tabs.
func (a *App) RegisterDefaults() {
	has := func() bool { return a.Active != "" }
	add := a.Cmds.Add
	add(Command{ID: "commandPalette", Title: "Command Palette", Category: "View", Keys: chords("Control+k"), Global: true, Hidden: true, Run: a.OpenPalette})
	add(Command{ID: "help", Title: "Keyboard Shortcuts", Category: "View", Keys: chords("?"), Run: func() { a.Help = true; a.notify() }})
	add(Command{ID: "focusSearch", Title: "Focus Search", Category: "View", Keys: chords("/", "Control+f"), Hidden: true, Run: call(&a.Hooks.FocusSearch)})
	add(Command{ID: "toggleSidebar", Title: "Toggle Sidebar", Category: "View", Keys: chords("Control+b"), Run: a.ToggleSidebar})
	add(Command{ID: "togglePanel", Title: "Toggle Bottom Panel", Category: "View", Keys: chords("Control+j"), Global: true, Run: a.TogglePanel})
	add(Command{ID: "popOutPanel", Title: "Pop Out Panel Tab", Category: "View", Run: call(&a.Hooks.PopOutPanel),
		Enabled: func() bool { _, ok := a.ActivePanelTab(); return ok }})
	add(Command{ID: "cycleTheme", Title: "Switch Theme (system, light, dark)", Category: "View", Keys: chords("Control+Shift+t"), Run: a.CycleTheme})
	add(Command{ID: "settings", Title: "Settings", Category: "Navigate", Keys: chords("Control+,"), Global: true, Run: func() { a.OpenTab(Route{Kind: RouteSettings}) }})
	add(Command{ID: "clusters", Title: "Clusters", Category: "Navigate", Run: func() { a.Navigate(Route{Kind: RouteHome}) }})
	add(Command{ID: "overview", Title: "Cluster Overview", Category: "Navigate", Enabled: has, Run: func() { a.Navigate(Route{Kind: RouteCluster, Context: a.Active}) }})
	add(Command{ID: "events", Title: "Event Stream", Category: "Navigate", Enabled: has, Run: func() { a.Navigate(Route{Kind: RouteEvents, Context: a.Active}) }})
	add(Command{ID: "newTab", Title: "New Tab", Category: "Tabs", Keys: chords("Control+t"), Global: true, Run: func() { a.OpenTab(a.Route().Cluster()) }})
	add(Command{ID: "closeTab", Title: "Close Tab", Category: "Tabs", Keys: chords("Control+w"), Global: true, Enabled: func() bool { return len(a.Tabs) > 0 },
		Run: func() { a.CloseTab(a.ActiveTab) }})
	add(Command{ID: "nextTab", Title: "Next Tab", Category: "Tabs", Keys: chords("Control+PageDown"), Global: true, Run: func() { a.CycleTab(1) }})
	add(Command{ID: "prevTab", Title: "Previous Tab", Category: "Tabs", Keys: chords("Control+PageUp"), Global: true, Run: func() { a.CycleTab(-1) }})
	add(Command{ID: "back", Title: "Back", Category: "Navigate", Keys: chords("Alt+Left"), Global: true, Run: a.Back})
	add(Command{ID: "forward", Title: "Forward", Category: "Navigate", Keys: chords("Alt+Right"), Global: true, Run: a.Forward})
	add(Command{ID: "openFile", Title: "Open Manifest File…", Category: "Actions", Keys: chords("Control+o"), Run: call(&a.Hooks.OpenFile)})
	add(Command{ID: "saveFile", Title: "Save Current YAML…", Category: "Actions", Keys: chords("Control+Shift+s"), Run: call(&a.Hooks.SaveFile)})
	add(Command{ID: "quit", Title: "Quit", Category: "Actions", Keys: chords("Control+q"), Global: true, Run: call(&a.Hooks.Quit)})

	a.Cmds.AddSource(func() []Command {
		c, ok := a.conns[a.Active]
		if !ok || c.State != Connected {
			return nil
		}
		ctx := a.Active
		var out []Command
		for _, g := range c.Sidebar {
			cat := "Navigate"
			if g.Name == "Custom Resources" {
				cat = "Custom Resources"
			}
			for _, it := range g.Items {
				if !it.Enabled {
					continue
				}
				r := Route{Kind: RouteList, Context: ctx, GVR: it.GVR}
				out = append(out, Command{ID: "nav:" + it.GVR, Title: it.Title, Category: cat, Run: func() { a.Navigate(r) }})
			}
		}
		return out
	})
	a.Cmds.AddSource(func() []Command {
		var out []Command
		for _, c := range a.Contexts {
			if c.ID == a.Active {
				continue
			}
			r := Route{Kind: RouteCluster, Context: c.ID}
			out = append(out, Command{ID: "ctx:" + c.ID, Title: "Switch to " + c.DisplayName, Category: "Clusters", Run: func() { a.Navigate(r) }})
		}
		return out
	})
	a.Cmds.AddSource(func() []Command {
		var out []Command
		for i, t := range a.Tabs {
			if i == a.ActiveTab {
				continue
			}
			id := t.ID
			out = append(out, Command{ID: "tab:" + t.Route.Path(), Title: "Go to Tab: " + a.TabTitle(t.Route), Category: "Tabs", Run: func() {
				for j, x := range a.Tabs {
					if x.ID == id {
						a.ActivateTab(j)
					}
				}
			}})
		}
		return out
	})
}
