// Package backend is all that the native client's screens and state know of
// klados: contexts and their connections, namespaces, kinds, lists, objects.
// internal/ui/backend/inproc implements it over the services of this process.
// It grows with the screens: a method is added when one needs it.
//
// # For the author of a screen
//
// Two rules hold for everything here.
//
//  1. The UI goroutine. Call every method, of Backend and of List, on it, and
//     every function you pass runs on it too, later, never inside the call.
//     So what a screen keeps needs no lock. No method waits for a cluster, the
//     disk or another goroutine's work: call them while drawing or handling an
//     event.
//  2. The context.Context. What a call starts ends when its ctx does, and only
//     then; there is nothing else to close. Once the ctx was cancelled on the
//     UI goroutine, no function passed with it runs again, not even for a
//     result that was already on its way. Cancelling returns at once; what
//     was held is let go of in the background.
//
// So a screen makes a ctx for itself, from the one of what it belongs to
// (state.Snapshot.Scope for what shows the active cluster), and cancels it when it
// closes. Results never have to be checked for being late. What replaces
// something else, the YAML of the object selected now, say, takes a ctx of its
// own, and the one before is cancelled first.
//
// Whatever is watched is given as a whole each time, first as it is now, and
// again after changes. Changes that come faster than the UI goroutine takes
// them are skipped, not queued: the newest arrives. What is given is shared
// with others: never modify it.
//
// Contexts are named by id (cluster.ContextID); KubeContext.DisplayName is
// what a user reads. Errors are those of services.AppService.Serve, whose text
// is for the user: *services.UnknownContextError, *cluster.UnavailableError
// (the cluster is down, or went down meanwhile), *services.ReadOnlyError.
//
// # For who adds a method
//
// A read goes through inproc's read, under which the gate of the connection
// refuses writes on every cluster, read-only or not. So a write cannot be
// passed off as a read. A write calls the service method that does it, with
// once and not with read (Change): the method checks for a read-only cluster
// and an outage by itself and names itself in the messages
// (services/readonly.go).
//
// The ctx of a write is that of the window, never of the screen it was begun
// on: a write that is cut off may take effect all the same, and the user is to
// be told what became of it wherever they are by then.
package backend

import (
	"context"
	"io"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/export"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// Post runs fn on the UI goroutine, soon, after what was posted before. It may
// be called from any goroutine, never waits, and never runs fn itself. After
// the window is gone it may drop fn.
type Post func(fn func())

// Backend is klados as the native client sees it. The package comment has the
// rules for calling it.
type Backend interface {
	// WatchContexts gives every context of the kubeconfigs in load order, with
	// the state of its connection and what is wrong with it (Status, Problem).
	WatchContexts(ctx context.Context, fn func([]cluster.KubeContext))

	// WatchIssues gives what in the kubeconfigs could not be loaded, and what
	// klados keeps under names of contexts and applies to none. DecideKept has the
	// latter of a name merged into a context of that name, or discarded with "",
	// and PreviewKept says what that would do. It holds for this client, from now
	// on: config.json, which has it, is not changed.
	WatchIssues(ctx context.Context, fn func(services.KubeconfigIssues))
	PreviewKept(ctx context.Context, name string, into cluster.ContextID, fn func(services.MergeSummary, error))
	DecideKept(ctx context.Context, name string, into cluster.ContextID, fn func(error))
	// DismissTLSNotice has read KubeconfigIssues.TLSNotice, for this client alone.
	DismissTLSNotice()
	// AddKubeconfig adds a file, or a copy of a text that klados keeps, and gives
	// the number of contexts that are new, or why it cannot be used, once. This
	// client alone knows of it. An import that has all of an older one takes its
	// place. RemoveKubeconfig takes out one that was added here (OwnKubeconfig),
	// with what is set for its contexts, and deletes it if it is a copy; with a
	// services.KeptCopyError all but that was done. PreviewKubeconfigRemoval says
	// what it would do. DeleteKubeconfigCopy deletes one of KubeconfigIssues.Left.
	AddKubeconfig(ctx context.Context, from NewKubeconfig, fn func(int, error))
	RemoveKubeconfig(ctx context.Context, path string, fn func(error))
	PreviewKubeconfigRemoval(ctx context.Context, path string, fn func(text string))
	DeleteKubeconfigCopy(ctx context.Context, path string, fn func(error))
	OwnKubeconfig(path string) bool

	// Connect connects the context, or, if it has a connection, asks its
	// cluster again now ("Retry now"). Disconnect ends the connection. What
	// comes of them shows in WatchContexts; a connection that could not even
	// be made has the cluster.ProblemKubeconfig. Of several calls for one context
	// the last counts.
	Connect(id cluster.ContextID)
	// Visit connects the context because the user goes to a place in it, unless
	// they disconnected it (KubeContext.ByHand) or it was tried already
	// (services.ClusterService.Visit).
	Visit(id cluster.ContextID)
	Disconnect(id cluster.ContextID)

	// Activate makes the context the one on screen, "" for none: klados finds
	// out what its cluster serves while it is, whenever it has a connection.
	// WatchKinds, WatchNamespaces and OpenList have nothing before that. It
	// does not connect. Of several calls the last counts.
	Activate(id cluster.ContextID)

	// Server is the address of its cluster that the context has in the kubeconfig now.
	Server(id cluster.ContextID) string

	// WatchNamespaces gives the names of the cluster's namespaces.
	WatchNamespaces(ctx context.Context, id cluster.ContextID, fn func(Namespaces))

	// WatchKinds gives what the cluster serves, in its order; nothing until
	// that was found out, once the context has been active.
	WatchKinds(ctx context.Context, id cluster.ContextID, fn func([]Kind))
	// FindKinds asks the cluster about kinds that WatchKinds does not give: it has
	// only the version of each that its group prefers. An error is that the cluster
	// could not be asked.
	FindKinds(ctx context.Context, id cluster.ContextID, names []KindName, fn func(map[KindName]Found, error))

	// OpenList opens a list of the objects of one kind. changed runs whenever
	// something List returns may have changed; draw again then. The list is
	// there at once, empty, and ends with ctx: it then returns nothing.
	// The kind is a GVR as in Kind.
	OpenList(ctx context.Context, id cluster.ContextID, gvr string, q Query, changed func()) List

	// Export writes all objects that a list with q has into a file, as "yaml" or
	// "json", once they have loaded with their details, and says what it wrote,
	// or why not, once. choose is asked where to, off the UI goroutine: "" is
	// nowhere, and name what to offer. Values that the lists do not keep
	// (realtime.Redacted) are not written either. ctx is that of the window.
	Export(ctx context.Context, id cluster.ContextID, gvr string, q Query, format string, choose func(ctx context.Context, name string) (path string, err error), fn func(Exported, error))

	// WatchObject follows one object by its name, from the cache a list of
	// its kind shares: large and secret values are missing (see
	// realtime.Redacted). For what a user reads or edits use ReadYAML.
	WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(Object))

	// WatchDetail is WatchObject for the page of the object: with the
	// descriptor of its kind, and with the values of its overview and of its
	// actions in the Record, as the lists compute theirs.
	WatchDetail(ctx context.Context, ref realtime.ObjectRef, fn func(Detail))
	// OpenPanel opens a template on an object, through the same gate as every
	// window of klados, and gives its state (panel.Local.Open). klados' own
	// templates are those of the plugin ui.App.
	OpenPanel(ctx context.Context, req realtime.PanelRequest, fn func(realtime.PanelState)) Panel

	// ReadYAML reads the object from the cluster as it is there, and gives its
	// YAML, or why not, once. managedFields says whether to keep
	// metadata.managedFields.
	ReadYAML(ctx context.Context, ref realtime.ObjectRef, managedFields bool, fn func(YAML, error))

	// ReadDrift reads the object as ReadYAML does, and gives what became of the
	// configuration that it was last applied with (yamledit.Drift), once.
	ReadDrift(ctx context.Context, ref realtime.ObjectRef, fn func(Drift, error))

	// ReadPart reads the object as ReadYAML does, and gives what is at a path in
	// it, "" for all of it, as a code block of a template shows it, once.
	ReadPart(ctx context.Context, ref realtime.ObjectRef, path string, fn func(Part, error))

	// ReadLog reads the lines of a container's log before a place in it
	// (logs.Streamer.ReadPage), and gives them, or why not, once.
	ReadLog(ctx context.Context, pod logs.Pod, page logs.PageOptions, fn func(logs.Page, error))
	// FollowLog gives what a container writes, as opts say; that it follows, with
	// times, is understood. fn gets every line, and the next ones only once
	// it has taken those: what nobody takes waits in the container's log. ended
	// runs once, when no more lines come: with nil at the end of the log, which
	// is also what a container that was restarted has, or why not. A cluster
	// that goes down ends it with a *cluster.UnavailableError, or, if its
	// connection broke before that was known, with what that says.
	FollowLog(ctx context.Context, pod logs.Pod, opts logs.LogOptions, fn func(logs.Batch), ended func(error))

	// SaveLog writes logs of a context, all that the cluster has of them, into the
	// file that choose names (see Export), as logs.Streamer.WriteAll does, and says
	// where to, "" for nowhere, and how much, or why not, once. told hears how much
	// it is by now. When it fails or ctx ends, no part of the file stays.
	SaveLog(ctx context.Context, id cluster.ContextID, of []logs.Whole, times bool, name string, choose func(ctx context.Context, name string) (path string, err error), told func(logs.Written), fn func(path string, written logs.Written, err error))

	// WatchMetrics gives what the cluster has metrics from; nothing until that
	// was looked for, once the context has been active.
	WatchMetrics(ctx context.Context, id cluster.ContextID, fn func(metrics.MetricsCapability))
	// ReadMetrics reads what an object used in the last minutes
	// (services.MetricsService.GetResourceMetrics), once, and ReadPluginMetrics
	// what plugins ask Prometheus about it, by the name of the plugin.
	ReadMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(*metrics.MetricsResponse, error))
	// ReadRowMetrics reads that of some rows of the list of pods or nodes, by the
	// name of the row (services.MetricsService.GetRowMetrics).
	ReadRowMetrics(ctx context.Context, id cluster.ContextID, gvr string, rows []realtime.ObjectKey, fn func(map[realtime.ObjectKey][]metrics.MetricResult, error))
	ReadPluginMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(map[string][]metrics.MetricResult, error))

	// AllowsWrites says whether the client was started to change clusters at
	// all; without it every cluster is ReadOnly. ReadOnly says whether this one
	// is now, which may be over before a Change begins: that is refused then.
	AllowsWrites() bool
	ReadOnly(id cluster.ContextID) bool
	// Refused is why the cluster does not let the user do something to any of the
	// objects (services.AppService.RefusalNow), and WatchRights runs fn when that
	// may be another.
	Refused(id cluster.ContextID, action, gvr string, objects ...services.ObjectName) string
	// AskRefused is Refused that waits for the cluster, for a second at most, and
	// gives its answer once.
	AskRefused(ctx context.Context, id cluster.ContextID, action, gvr string, object services.ObjectName, fn func(why string))
	// RefusedSome is about all of the objects at once (services.AppService.RefusalOfSomeNow).
	RefusedSome(id cluster.ContextID, action, gvr string, objects ...services.ObjectName) string
	WatchRights(ctx context.Context, id cluster.ContextID, fn func())
	// Dependents counts what the cluster deletes along with the targets
	// (services.Bulk.Dependents), once.
	Dependents(ctx context.Context, id cluster.ContextID, gvr string, targets []services.BulkTarget, fn func([]services.Dependents, error))
	// Revisions reads what a Deployment, StatefulSet or DaemonSet can be rolled
	// back to, in any order, once.
	Revisions(ctx context.Context, ref realtime.ObjectRef, fn func([]services.RolloutRevision, error))
	// Change does op to every target of req. progress is given the results so
	// far, in the order they come; done, once, those of all targets in theirs,
	// or why none was begun. ctx is that of the window (see above). After stop
	// no more targets are begun, and done tells which were not.
	Change(ctx context.Context, op services.BulkOp, req services.BulkRequest, progress func([]services.BulkResult), done func([]services.BulkResult, error)) (stop func())

	// SaveYAML replaces the object by the one that text describes, which was
	// edited from base, and gives it as the cluster keeps it, or why not, once.
	// It is sent as the version that base is, whatever the text says, so that
	// the cluster refuses it if the object is another one by now
	// (apierrors.IsConflict). Nothing is sent of a text that is no object, or
	// not this one (*yamledit.Error). *yamledit.Refused says what the cluster
	// found fault with, by line. ctx is that of the window (see above).
	SaveYAML(ctx context.Context, ref realtime.ObjectRef, base YAML, text string, managedFields bool, fn func(YAML, error))

	// Try asks the cluster what Send would do, and gives that, or what is wrong
	// with the object, once. It changes nothing (a dry run), so it is there for a
	// cluster that is read-only too. An error that names fields has them as
	// metav1 causes.
	Try(ctx context.Context, id cluster.ContextID, m Manifest, fn func(Trial, error))
	// Send creates the object, or applies it, and gives it as the cluster keeps it,
	// or why not, once. If that would change fields that others manage, it is a
	// *services.OthersError, but with the ticket of just these (Trial.Ticket). ctx is
	// that of the window (see above).
	Send(ctx context.Context, id cluster.ContextID, m Manifest, ticket string, fn func(Kept, error))
	// Templates are texts to begin an object of a kind with, at least one, once.
	Templates(ctx context.Context, id cluster.ContextID, kind Kind, fn func([]resource.Template, error))
	// Schema gives the JSON Schema of a kind, with all that it refers to under
	// "definitions", or why there is none, once.
	Schema(ctx context.Context, id cluster.ContextID, kind Kind, fn func(map[string]any, error))

	// OpenShell runs a shell in a container until ctx ends, which is that of the
	// window: "bash", or exec.Auto for the best that is there. began tells which
	// one runs, "" if that cannot be told. out gets what it writes, on a goroutine
	// of its own and not the UI goroutine: while out does not return, the program
	// waits. ended runs once, after out got the last of it: with nil if the program
	// ended well, a CodeExitError of k8s.io/client-go/util/exec with its exit
	// code, *exec.EndedError once the cluster is read-only, *exec.NotFoundError if
	// the container does not have it, or why it could not be opened or broke off.
	OpenShell(ctx context.Context, in Container, shell string, out io.Writer, began func(name string), ended func(error)) Shell

	// BrowseVolume makes a pod in the namespace of a volume claim that has it
	// mounted, as the settings of the context say but for what with has, and gives
	// it, or why not, once: a pod to open a shell in once it runs. The pod with the ID instead,
	// "" for none, is deleted first. One that klados has already for the claim
	// is given too. LeaveVolume deletes the pod with that ID, also in a cluster
	// that is read-only by now; the end of klados deletes them all. ctx is that
	// of the window (see above).
	BrowseVolume(ctx context.Context, claim realtime.ObjectRef, with config.VolumeBrowserConfig, instead string, fn func(VolumePod, error))
	LeaveVolume(ctx context.Context, id string, fn func(error))
	// Leftovers looks for the pods of BrowseVolume that another klados left in
	// the cluster, once, and gives those that the user is to be asked about: the
	// settings may have it delete some by itself, or not look at all. ctx is that
	// of the window. DeleteLeftovers deletes what is left over for sure, and of
	// what is Unsure the asked ones ("namespace/name").
	Leftovers(ctx context.Context, id cluster.ContextID, fn func([]services.OrphanPodDTO, error))
	DeleteLeftovers(ctx context.Context, id cluster.ContextID, asked []string, fn func(error))

	// RunAction does what the user chose in a panel, or says why not, once: a
	// question to the user is an answer too (services.PluginService.RunAction).
	// It says which panel and what was clicked, never what that does. ctx is
	// that of the window (see above). PreviewAction tells what the action would
	// change that a question is about, and changes nothing.
	RunAction(ctx context.Context, req services.ActionRequest, fn func(services.ActionResult))
	PreviewAction(ctx context.Context, req services.ActionRequest, fn func(services.ActionResult))

	// WatchPlugins gives the installed plugins, with what they add, none if the
	// client was started without them (LoadsPlugins); and the operations, also
	// those of klados' own panels.
	LoadsPlugins() bool
	WatchPlugins(ctx context.Context, fn func(Plugins))
	// InstallPlugin fetches a plugin from a file, a folder or a registry (oci://),
	// ReviewPlugin asks about one that is installed, and AnswerPlugin answers a
	// question of theirs: what klados makes of it, or why not, once. The question
	// of what a plugin may do is klados' (services.PluginQuestion). The client runs
	// no JavaScript, so a yes trusts none that the user does not trust already.
	InstallPlugin(ctx context.Context, from string, login *RegistryLogin, fn func(services.PluginAnswer, error))
	ReviewPlugin(ctx context.Context, name string, fn func(services.PluginAnswer, error))
	AnswerPlugin(ctx context.Context, q *services.PluginQuestion, yes bool, fn func(services.PluginAnswer, error))
	// ChangePlugin does op to a plugin, and says why it could not, once.
	ChangePlugin(ctx context.Context, op PluginOp, name string, fn func(error))
	// RunCommand has the program of a plugin do one of its commands on a cluster,
	// and says why it could not begin, once.
	RunCommand(ctx context.Context, id cluster.ContextID, plugin, command string, fn func(error))
	// UseKladosColumns has the lists of a kind show klados' own columns and not
	// those that a plugin chose, or the plugin's again, for as long as the client
	// runs.
	UseKladosColumns(gvr string, on bool)
	// CancelOperation has an operation stop after the step in progress.
	CancelOperation(id string)

	// ReadPluginSettings gives what a plugin has stored of its settings, once, and
	// SavePluginSettings has it store all of them, or says why it did not. They are
	// JSON objects. No cluster changes.
	ReadPluginSettings(ctx context.Context, name string, fn func(values string, err error))
	SavePluginSettings(ctx context.Context, name, values string, fn func(error))
	// PluginAccess is what the manifest of a plugin declares; nothing for one that
	// is not active.
	PluginAccess(name string) plugin.PermissionSet

	// PanelText gives all of a long text of a panel's state, whose model has the
	// beginning of it, or why not, once. A *services.ActionRefusal with
	// RefusedRevision says that another state took that one's place.
	PanelText(ctx context.Context, req services.PanelTextRequest, fn func(string, error))

	// WatchForwards gives the port-forwards of a context: those of this client,
	// then those of config.json, which are the desktop app's and never run here.
	WatchForwards(ctx context.Context, id cluster.ContextID, fn func([]Forward))
	// ForwardPorts reads the TCP ports of a pod, a Service or a workload, once.
	ForwardPorts(ctx context.Context, ref realtime.ObjectRef, fn func([]ForwardPort, error))
	// StartForward makes a port-forward and gives it, or why not, once: it runs
	// from then on (portforward.Manager), whatever becomes of ctx, until it is
	// stopped or its cluster is disconnected. ChangeForward stops one, starts it
	// again or removes it. ctx is that of the window.
	StartForward(ctx context.Context, f portforward.ForwardSpec, fn func(portforward.ForwardSpec, error))
	ChangeForward(ctx context.Context, id cluster.ContextID, forward string, to ForwardChange, fn func(error))

	// RevealSecret gives the base64 of a value of a Secret that a panel's state
	// offers to reveal, or why not, once; as for PanelText, that state may be gone.
	// For a click of the user only: klados writes down each call.
	RevealSecret(ctx context.Context, req services.SecretRequest, fn func(string, error))

	// OnTopics gives every event published from now on on the named topics
	// (CLAUDE.md, "Events"), one after another, none skipped. It is for news
	// that no other method gives.
	OnTopics(ctx context.Context, topics []string, fn func(realtime.TopicEvent))

	// Saved is what SaveActive, SaveNamespaces and SaveLeft kept in the last
	// run of the client. klados connects the active context by itself at the
	// start if it was connected.
	Saved() Saved
	SaveActive(id cluster.ContextID)
	SaveNamespaces(id cluster.ContextID, namespaces []string)
	SaveLeft(id cluster.ContextID, left Left)

	// Settings are those of the user for the context, "" for the ones that
	// hold for all: as config.json has them, and over that what the functions
	// below changed, also in the runs before.
	Settings(id cluster.ContextID) config.ResolvedPrefs
	// Setting is one of them, by its path in config.json (config.Overlay), and
	// where it comes from. SettingPaths are the paths below one that have a value.
	Setting(id cluster.ContextID, path string) config.Value
	SettingPaths(id cluster.ContextID, below string) []string
	// SaveSetting has another value from now on, nil for that nothing is set, or
	// says why it cannot be. ResetSetting goes back to what config.json has.
	SaveSetting(id cluster.ContextID, path string, value any) error
	ResetSetting(id cluster.ContextID, path string)
	// SaveColumns keeps the columns of a kind as the user has them in the
	// context; nil are those of the kind.
	SaveColumns(id cluster.ContextID, gvr string, prefs *config.GVRColumnPrefs)
	// SaveCompactRows keeps the height of the rows: of all contexts, or of this
	// one if it has a setting of its own.
	SaveCompactRows(id cluster.ContextID, compact bool)
	// SaveFavorites keeps the favourite namespaces of the context, which are
	// among its Settings, and SaveRecent those last used (Saved).
	SaveFavorites(id cluster.ContextID, namespaces []string)
	SaveRecent(id cluster.ContextID, namespaces []string)

	// Filters are the saved filters of a kind: those of config.json, and the ones
	// that SaveFilters keeps, for all contexts and then for this one.
	Filters(id cluster.ContextID, gvr string) []Filter
	// FilteredKinds are the GVRs of the kinds that have any.
	FilteredKinds(id cluster.ContextID) []string
	// SaveFilters replaces those of the user's own that a kind has in the
	// context, "" for those of all.
	SaveFilters(id cluster.ContextID, gvr string, filters []config.SavedFilter)
}

// NewKubeconfig is one to add: a file where it is, or a text.
type NewKubeconfig struct{ Path, Text string }

// Forward is a port-forward.
type Forward struct {
	portforward.ForwardSpec
	// Own: it is this client's.
	Own bool
}

// ForwardPort is a port of an object that can be forwarded, 0 for none.
type ForwardPort struct {
	Port            int
	Name, Container string
}

// ForwardChange is what ChangeForward does.
type ForwardChange int

const (
	RunForward ForwardChange = iota
	StopForward
	RemoveForward
)

// Plugins is what is known of the plugins.
type Plugins struct {
	// List has each with its templates, and what it may do (Grants).
	List []plugin.PluginInfo
	// Commands are those that the program of a plugin does, and Sidebar the
	// entries of the manifests, both of active plugins.
	Commands []plugin.CommandEntry
	Sidebar  []plugin.SidebarEntry
	// Schemas are the JSON schemas of the settings of active plugins, by name.
	Schemas map[string]string
	// Operations go on, or ended lately; the newest first.
	Operations []services.Operation
}

// PluginOp is what a user does to a plugin.
type PluginOp int

const (
	ReloadPlugin PluginOp = iota
	EnablePlugin
	DisablePlugin
	UninstallPlugin
	// DevelopPlugin has klados ask nothing when its files change, and
	// ReleasePlugin has it ask again.
	DevelopPlugin
	ReleasePlugin
)

// RegistryLogin is kept for the registry of a plugin, where docker keeps them.
type RegistryLogin struct {
	User, Password string
	// Insecure: the registry is asked by HTTP, for as long as the client runs.
	Insecure bool
}

// Namespaces is what is known of the namespaces of a cluster.
type Namespaces struct {
	// Names is sorted.
	Names []string
	// Status says how good Names is: StateUnspecified or StateSyncing until
	// they are known, StateForbidden for a user who may not list them.
	Status realtime.Status
}

// KindName is a kind as an object says it.
type KindName struct{ APIVersion, Kind string }

// Found is what the cluster serves of a KindName. Without a GVR it is nothing, or
// Err says why that is not known.
type Found struct {
	Kind
	Err error
}

// Kind is a resource the API server serves.
type Kind struct {
	// GVR as klados writes it: "apps.v1.deployments", "core.v1.pods".
	GVR        string
	Kind       string
	Namespaced bool
	// Unlisted: there is no list of the kind, as of a TokenReview.
	Unlisted bool
}

// Object is one object as a watch sees it.
type Object struct {
	// Nil while there is none: not loaded yet, or not in the cluster; Status
	// tells which.
	Record *realtime.Record
	Status realtime.Status
}

// VolumePod is a pod that BrowseVolume made.
type VolumePod struct {
	// ID is what LeaveVolume takes.
	ID  string
	Ref realtime.ObjectRef
}

// Container is one of a pod's.
type Container struct {
	Context              cluster.ContextID
	Namespace, Pod, Name string
}

// Shell is one that OpenShell opened. Its methods may be called from any
// goroutine, at once, and never wait. What is sent before it is open waits for
// that, and what is sent after its end is lost.
type Shell interface {
	Input(p []byte)
	// Answer is Input for what the terminal says by itself when the program
	// asks it something. It is dropped while the program reads nothing.
	Answer(p []byte)
	Resize(cols, rows int)
}

// Detail is an object as its page shows it.
type Detail struct {
	Object
	// Descriptor is that of the kind, never nil. The Record has the cell
	// OverviewCell of each of its overview fields, and ActionCell of each
	// action with a DisabledWhen.
	Descriptor *resource.Descriptor
}

// OverviewCell names the cell of an overview field in a Record.
func OverviewCell(f resource.OverviewField) string { return f.Cell() }

// ActionCell names the cell that is true while an action cannot be done.
func ActionCell(a resource.Action) string { return "action:" + a.Name }

// Panel is a template that is open (OpenPanel). It closes with its ctx.
type Panel interface {
	// SetHost replaces what the window adds: its namespaces, the chosen tabs,
	// and whether it shows the panel. A hidden one is not evaluated.
	SetHost(host realtime.PanelHost)
	// SetInput takes what was typed into a form of it; the answer is a model with
	// its Rev as the form's inputRev.
	SetInput(in realtime.PanelInput)
}

// YAML is an object as a user reads and edits it, all values in it.
type YAML struct {
	Text string
	// UID and ResourceVersion of the object read, to tell whether a
	// realtime.Record is a newer version, or another object of that name.
	UID, ResourceVersion string
}

// Drift is an object beside what it was last applied with, as YAML.
type Drift struct {
	// Applied is that configuration, "" if it has none. Now is what the object
	// has of the fields in it, and All what it has at all, with the Unset ones
	// beside those.
	Applied, Now, All string
	// Values has the same three with the values of a Secret, which they are without. It is
	// nil for another object.
	Values               *Drift
	Unset                int
	UID, ResourceVersion string
}

// Manifest is an object that a user wrote down.
type Manifest struct {
	GVR    string
	Object map[string]any
	// Create: there must be none of its name yet. Otherwise it is applied, by the
	// cluster (server-side apply), whether there is one or not.
	Create bool
	// Left are fields that the user left out of Object, as others manage them:
	// without them it is not made, if it is gone by now (services.ErrGone).
	Left []string
}

// Trial is what sending a Manifest would do.
type Trial struct {
	// Untried is why the cluster was not asked, and Lines then all that would be
	// sent. "" if it was.
	Untried string
	// Exists: there is one of its name, which would be changed.
	Exists bool
	// Lines are what would be different, all of a new object, nil if nothing
	// would. They are without the values of a Secret; Values are the lines with
	// them, nil for another object.
	Lines, Values []yamledit.Line
	// Conflicts are the fields to be changed that others manage. The Lines have
	// them taken over, for which Send needs the Ticket. Open has the values of a
	// Secret, nil for another object.
	Conflicts, Open []services.FieldConflict
	Ticket          string
	// Kept is the object as it is.
	Kept
}

// Kept names a version of an object.
type Kept struct{ Name, UID, ResourceVersion string }

// Part is an object, or a part of it, as text for a code block
// (docs/PLUGIN_UI.md 4.4.7).
type Part struct {
	// Found: there is something at the path.
	Found bool
	Text  string
	// Language is "yaml", "text" for a string, or "base64" for a value that is
	// no text.
	Language string
	// Truncated: there is more than is shown of a text.
	Truncated bool
	// Hidden: a Secret's values were left out.
	Hidden bool
}

// Query is what a List shows and in which order.
type Query struct {
	// Namespaces selects; none means all. Ignored for a kind without them.
	Namespaces []string
	// FieldSelector is asked of the API server: such a list shares nothing
	// with others.
	FieldSelector string
	Filter        realtime.Filter
	Sort          realtime.Sort
}

// List is an open list of the objects of one kind in one context, sorted and
// filtered by the realtime engine. It ends with the ctx of Backend.OpenList.
//
// All its methods answer at once from memory, about one version within one
// frame: nothing it returns changes between two methods of one event handler
// or view function, but for rows that move while it runs (Window's Version).
type List interface {
	// SetQuery asks for another query. The rows of the one before stay, with
	// their status, until the new one has an answer, and then change at once
	// (Pending). Of several calls the last counts.
	SetQuery(q Query)
	// Query is the last one asked for.
	Query() Query
	// Pending: Window, Status and Facets still answer for the query before
	// Query, or, while a new list opens, for none.
	Pending() bool
	// Descriptor has the columns to show, in order (Columns; the Hidden ones
	// are off until the user wants them). Nil for the first moment. A cell is
	// Record.Cell(column.ColumnID()).
	Descriptor() *resource.Descriptor
	// Window returns rows of the current order, as realtime.View.Window: ask
	// each frame for what the frame shows. An anchor keeps a row in its place
	// while others come and go.
	Window(req realtime.WindowRequest) realtime.WindowResult
	// Keys are the objects of rows [offset, offset+limit) of the current order,
	// limit 0 for all from offset, loaded in Window or not. The slice is the
	// caller's.
	Keys(offset, limit int) (keys []realtime.ObjectKey, total int, version uint64)
	// Status is how good the rows are, with the progress of a load and, for
	// kinds loaded in two steps, of their details (Status.Details).
	Status() realtime.Status
	// LoadDetails loads what the rows lack while Status().Details.OnDemand.
	LoadDetails()
	// Facets counts label keys, namespaces and so on over the list without
	// its filter, for suggestions, and the values of a cell over the rows that
	// the filter leaves without its terms on that cell. It gives one result per
	// request. A newer
	// call replaces one that was not answered yet.
	Facets(reqs []realtime.FacetRequest, fn func([]realtime.FacetResult))
}

// Exported is what Export wrote.
type Exported struct {
	// Path is that of the file, "" if the user chose none.
	Path string
	export.Counts
	// State is StatePartial or StateDisconnected if objects may be missing, and
	// Details why parts of them are, StateUnspecified if none.
	State, Details realtime.SourceState
}

// Filter is a saved filter of a kind.
type Filter struct {
	config.SavedFilter
	// Own: SaveFilters keeps it. The others are the settings', and stay as they
	// are.
	Own bool
	// Everywhere: it is for all contexts.
	Everywhere bool
}

// Left is how the user left a context.
type Left struct {
	// GVR is the kind that was listed, Filter the text over the list, and Top how
	// far it was scrolled.
	GVR, Filter string
	Top         float64
	// Object was open, its GVR is "" for none and its Context empty; Tab is which
	// one of it, and Full that it had the whole page.
	Object realtime.ObjectRef
	Tab    string
	Full   bool
}

// Saved is what the client remembers of its last run.
type Saved struct {
	// Active is the context that was on screen, "" for none. It may not be
	// loaded any more.
	Active cluster.ContextID
	// Namespaces has the selected ones of every context that had not all.
	Namespaces map[cluster.ContextID][]string
	// Left has how every context was left.
	Left map[cluster.ContextID]Left
	// Recent has the namespaces used last, by context, the last one first.
	Recent map[cluster.ContextID][]string
}
