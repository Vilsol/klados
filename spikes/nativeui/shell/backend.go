package shell

// Backend is klados as the shell needs it. The klados implementation
// (shell/demo/kbackend) calls the in-process services; tests use either
// that or a fake. Connect, Namespaces and Kinds may block on the network
// and are called on goroutines, never on the UI thread.
type Backend interface {
	Contexts() []ContextInfo
	Connect(id string) error
	Namespaces(id string) ([]string, error)
	// Kinds are the descriptors (plus discovered kinds without one) and
	// the GVRs the cluster serves.
	Kinds(id string) (map[string]Kind, map[string]bool, error)
	// ActiveNamespace is the namespace session.json remembers ("" is all).
	ActiveNamespace(id string) string
	SetActiveNamespace(id, ns string) error

	Prefs() (Prefs, error)
	SetPrefs(Prefs) error
	UI() (UIState, error)
	SaveUI(UIState) error
}

// ContextInfo is a kubeconfig context (cluster.KubeContext): ID is the
// reference, DisplayName what the user sees.
type ContextInfo struct {
	ID, Name, DisplayName string
	Cluster, User         string
	Namespace             string
	SourcePath            string
}

// Prefs are the config.json settings the shell edits (config.Config).
type Prefs struct {
	Theme           string // system, light, dark
	FontSize        int    // 10..24, 0 is the default 13
	CompactRows     bool
	ReadOnly        bool
	AccentColor     string
	StartupBehavior string // last, chooser, specific
	StartupCluster  string
	TerminalWebGL   bool
	MetadataFirst   bool
	FullSweep       string // always, onDemand, auto
	VolumeImage     string
	VolumeDeadline  int // activeDeadlineSeconds, 0 unset
	Keybindings     map[string]string
}

// UIState is what session.json keeps for the window (session.Session).
type UIState struct {
	Tabs             []TabState
	ActiveTab        int
	SidebarCollapsed bool
	SidebarWidth     int
	TerminalFontSize int
	Window           Geometry
	LastContext      string
}

// TabState is session.TabState.
type TabState struct {
	Context, GVR, Namespace, Name string
}

// Geometry is a window's place and size in logical pixels; zero is unknown.
type Geometry struct{ X, Y, W, H int }
