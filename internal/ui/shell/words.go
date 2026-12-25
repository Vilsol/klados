package shell

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Connection is what to say about the connection of a context.
type Connection struct {
	// Label is a word or two, as in the web app.
	Label   string
	Message string
	Tone    list.Tone
	// Up: it has a connection, or tries to; Retry: asking again now may help.
	Up, Retry bool
}

// ConnectionOf says how a context is connected.
func ConnectionOf(kc cluster.KubeContext) Connection {
	c := Connection{Label: "connected", Up: kc.Status != cluster.StatusDisconnected}
	switch kc.Status {
	case cluster.StatusConnected:
		c.Tone = list.OK
	case cluster.StatusConnecting:
		c.Tone, c.Label = list.Info, "connecting"
	case cluster.StatusError:
		c.Tone, c.Label, c.Retry = list.Bad, "error", true
	default:
		c.Tone, c.Label = list.Neutral, "not connected"
	}
	p := kc.Problem
	if p == nil {
		return c
	}
	c.Message = p.Message
	switch {
	case p.Kind == cluster.ProblemCredentials && kc.Status == cluster.StatusConnecting:
		c.Label = "waiting for credentials"
	case p.Kind == cluster.ProblemCredentials:
		c.Label = "no credentials"
	case p.Kind == cluster.ProblemUnreachable && kc.Status == cluster.StatusError:
		c.Label = "unreachable"
	case p.Kind == cluster.ProblemCertificate && kc.Status == cluster.StatusError:
		c.Label = "certificate refused"
	case p.Kind == cluster.ProblemKubeconfig:
		// Nothing was connected.
		c.Label, c.Up = "cannot connect", false
	case kc.Status == cluster.StatusConnected:
		// It answers, but not with what was asked for.
		c.Tone, c.Label = list.Warn, "connected, "+string(p.Kind)
	}
	return c
}

// Unverified says that nobody checks the certificate of a context's API server, and
// by whose word, "" when it is checked.
func Unverified(kc cluster.KubeContext) string {
	switch kc.Unverified {
	case "":
		return ""
	case cluster.UnverifiedByKubeconfig:
		return "certificate not checked, by its kubeconfig"
	}
	return "certificate not checked, by its settings"
}

// Banner is what is wrong with the cluster on screen, "" for nothing.
type Banner struct {
	Text  string
	Tone  list.Tone
	Retry bool
	// Connect: the user disconnected it, and may connect it again.
	Connect bool
}

// byHand is said of a cluster that the user disconnected, as in the web app.
const byHand = "You disconnected it. It stays so until you connect it, or klados ends."

func (s *Shell) Banner() Banner {
	kc, ok := s.active()
	if ok && kc.ByHand && kc.ID != s.visiting {
		return Banner{Text: kc.DisplayName + " is not connected. " + byHand, Tone: list.Neutral, Connect: true}
	}
	if !ok || kc.Problem == nil || kc.Status == cluster.StatusDisconnected {
		return Banner{}
	}
	c := ConnectionOf(kc)
	text := kc.DisplayName + ": " + c.Label + ". " + tries(kc, c)
	tone := list.Warn
	if kc.Status == cluster.StatusError {
		tone = list.Bad
	}
	return Banner{Text: text, Tone: tone, Retry: c.Retry}
}

// tries is why a cluster is not there, and whether klados goes on asking it.
func tries(kc cluster.KubeContext, c Connection) string {
	if kc.Status == cluster.StatusError && (kc.Problem.Kind == cluster.ProblemUnreachable || kc.Problem.Kind == cluster.ProblemCertificate) {
		return strings.TrimSuffix(c.Message, ".") + ". Klados keeps trying."
	}
	return c.Message
}

func (s *Shell) active() (cluster.KubeContext, bool) {
	snap := s.Snapshot()
	return snap.Context(snap.Active)
}

// Page is what stands in place of a list.
type Page struct {
	Title, Text string
	// Connect is the label of a button that connects the active context, or
	// tries again, "" for none.
	Connect string
	Busy    bool
	// Cancel: it can be left at that (Shell.Cancel).
	Cancel bool
}

// placeName is what the user went to, in a sentence.
func (s *Shell) placeName() string {
	switch p := s.Place(); {
	case p.Object != (ObjectID{}):
		return p.Object.Name
	case p.Plugin == ClusterOverview:
		return "the overview"
	case p.Plugin != (PluginPage{}):
		return "the page"
	default:
		return s.Label(p.GVR)
	}
}

// Page says whether there is something to show in place of the list. A list
// that has rows stays while there is a connection, and the Banner says what is
// wrong with it.
func (s *Shell) Page() (Page, bool) {
	kc, ok := s.active()
	if !ok {
		return Page{}, false
	}
	c := ConnectionOf(kc)
	connecting := Page{
		Title: "Connecting to " + kc.DisplayName + "…", Text: cmp.Or(c.Message, "You will see "+s.placeName()+" as soon as the cluster answers."),
		Busy: true, Cancel: true,
	}
	switch l := s.List(); {
	case !c.Up && kc.Status == cluster.StatusError:
		return Page{Title: "Klados cannot connect to " + kc.DisplayName, Text: c.Message, Connect: "Try again"}, true
	case kc.ID == s.visiting:
		return connecting, true
	case kc.ByHand:
		return Page{Title: kc.DisplayName + " is not connected", Text: byHand, Connect: "Connect"}, true
	case !c.Up:
		return Page{Title: kc.DisplayName + " is not connected", Text: "Connect to see what is in the cluster.", Connect: "Connect"}, true
	case l != nil && l.Table != nil && l.Table.Total() > 0:
	case kc.Status == cluster.StatusConnecting:
		return connecting, true
	case kc.Status == cluster.StatusError:
		return Page{Title: kc.DisplayName + ": " + c.Label, Text: tries(kc, c), Connect: "Retry now"}, true
	}
	return Page{}, false
}

// The orders of the list of clusters, besides that by name.
const (
	ByState = "state" // the connected ones first
	ByFile  = "file"  // as in the kubeconfigs
	ByName  = "name"  // as "", chosen
	// ByColumn is that of a column (SortClusters).
	ByColumn = "column"
)

// Clusters are the contexts that have the words of filter in one of their names,
// cluster, user or file, in an order, "" for by name, but the favourites first.
func Clusters(list []cluster.KubeContext, filter, order string, favorites []string) []cluster.KubeContext {
	words := strings.Fields(strings.ToLower(filter))
	var out []cluster.KubeContext
	for _, kc := range list {
		in := strings.ToLower(strings.Join([]string{kc.DisplayName, kc.Name, kc.Cluster, kc.User, kc.SourcePath}, "\n"))
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(in, w) }) {
			out = append(out, kc)
		}
	}
	last := func(first bool) int {
		if first {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b cluster.KubeContext) int {
		by := last(slices.Contains(favorites, string(a.ID))) - last(slices.Contains(favorites, string(b.ID)))
		if by == 0 && order == ByState {
			by = last(ConnectionOf(a).Up) - last(ConnectionOf(b).Up)
		}
		if by != 0 || order == ByFile {
			return by
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)), strings.Compare(string(a.ID), string(b.ID)))
	})
	return out
}

// Kept says what is kept under a name of contexts and applies to none, by kind and
// number, never by value.
func Kept(p services.ParkedContext) string {
	var out []string
	add := func(n int, one, many string) {
		if n == 1 {
			out = append(out, one)
		} else if n > 1 {
			out = append(out, list.Count(n)+" "+many)
		}
	}
	yes := func(b bool) int { return map[bool]int{true: 1}[b] }
	protects := yes(slices.Contains(p.Settings.Settings, "readOnly"))
	add(protects, "read-only", "")
	add(len(p.Settings.Settings)-protects, "a cluster setting", "cluster settings")
	add(yes(p.Settings.PrometheusURL), "a Prometheus address", "")
	add(p.Settings.Forwards, "a port-forward", "port-forwards")
	add(yes(p.Session.Namespace), "a namespace", "")
	add(p.Session.Tabs, "an open tab", "open tabs")
	add(yes(p.Settings.StartupCluster), "the cluster at the start", "")
	add(yes(p.Session.Connected), "a connection", "")
	if len(out) == 0 {
		return "nothing but the name"
	}
	return strings.Join(out, ", ")
}

// Selection is what the namespaces selected are called.
func (s *Shell) Selection() string {
	switch selected := s.Snapshot().Selected; len(selected) {
	case 0:
		return "All namespaces"
	case 1:
		return selected[0]
	default:
		return list.Count(len(selected)) + " namespaces"
	}
}
