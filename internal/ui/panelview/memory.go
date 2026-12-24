package panelview

// Scope says for whom the session keeps what the user chose in a panel.
type Scope struct {
	// Kind is the plugin, the template and the kind of object; an open section
	// is open on every object of it.
	Kind string
	// Object is its context, namespace and name; a chosen tab belongs to one.
	Object string
}

type choice struct{ what, kind, object, k string }

// Session is what the users of a window chose in its panels, until it closes.
// It belongs to the UI goroutine.
type Session struct{ chosen map[choice]any }

// NewSession remembers nothing yet.
func NewSession() *Session { return &Session{chosen: map[choice]any{}} }

// Memory of one panel, by the k of its blocks.
type Memory struct {
	s     *Session
	scope Scope
}

// Memory is that of the panels of a scope.
func (s *Session) Memory(scope Scope) Memory { return Memory{s: s, scope: scope} }

func (m Memory) section(k string) choice { return choice{"section", m.scope.Kind, "", k} }
func (m Memory) of(what, k string) choice {
	return choice{what, m.scope.Kind, m.scope.Object, k}
}

// Open says whether section k is open; first is how it starts.
func (m Memory) Open(k string, first bool) bool {
	if open, ok := m.s.chosen[m.section(k)].(bool); ok {
		return open
	}
	return first
}

// SetOpen opens or closes section k.
func (m Memory) SetOpen(k string, open bool) { m.s.chosen[m.section(k)] = open }

// CardOpen says whether card k is open, which belongs to one object: its cards
// come from a repeat.
func (m Memory) CardOpen(k string, first bool) bool {
	if open, ok := m.s.chosen[m.of("card", k)].(bool); ok {
		return open
	}
	return first
}

// SetCardOpen opens or closes card k.
func (m Memory) SetCardOpen(k string, open bool) { m.s.chosen[m.of("card", k)] = open }

// Tab is the tab chosen in block k, "" for none.
func (m Memory) Tab(k string) string {
	id, _ := m.s.chosen[m.of("tab", k)].(string)
	return id
}

// SetTab chooses one.
func (m Memory) SetTab(k, id string) { m.s.chosen[m.of("tab", k)] = id }

// WantTab has the panels of a kind (Scope) open the tab id, whatever was chosen
// there before.
func (s *Session) WantTab(kind, id string) { s.chosen[choice{"want", kind, "", ""}] = id }

// WantedTab is that tab, for the first block that has it: which says so by has.
func (m Memory) WantedTab(has func(id string) bool) string {
	key := choice{"want", m.scope.Kind, "", ""}
	id, _ := m.s.chosen[key].(string)
	if id == "" || !has(id) {
		return ""
	}
	delete(m.s.chosen, key)
	return id
}

// ShowAll says whether block k shows all of a long text.
func (m Memory) ShowAll(k string) bool {
	all, _ := m.s.chosen[m.of("all", k)].(bool)
	return all
}

// SetShowAll does that, or shows the start again.
func (m Memory) SetShowAll(k string, all bool) { m.s.chosen[m.of("all", k)] = all }
