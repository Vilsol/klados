package shell

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
)

const (
	storageClasses = "storage.k8s.io.v1.storageclasses"
	// Claims is the kind whose volumes can be browsed, by the action Browse,
	// which is the window's to do: Act does not know it.
	Claims = "core.v1.persistentvolumeclaims"
	Browse = "browse-volume"
	// Forward is the window's to do too.
	Forward = "forward-port"
)

// Action is one of those on the page of an object.
type Action struct {
	Name, Label string
	// Off is why it cannot be done now, "" if it can.
	Off string
	// Deletes: they stand apart.
	Deletes bool

	uid string // of the object they were read of
}

// act is how an action is done.
type act struct {
	op services.BulkOp
	// atOnce: without a question.
	atOnce bool
	// says is what the question says of it, and title and verb what is on the
	// dialog and its button, if they are not those of the op.
	says, title, verb string
	// Of a deletion.
	propagation metav1.DeletionPropagation
	force       bool
}

// acts are the actions of ActionsToolbar.svelte by their names in a
// descriptor, with its words. "drain" and "edit-yaml" are tabs.
var acts = map[string]act{
	"pause":    {op: services.BulkPause, atOnce: true},
	"resume":   {op: services.BulkResume, atOnce: true},
	"uncordon": {op: services.BulkUncordon, atOnce: true},
	"scale":    {op: services.BulkScale},
	"expand":   {op: services.BulkExpand, verb: "Expand"},
	"delete":   {op: services.BulkDelete},
	"restart":  {op: services.BulkRestart, says: "A rolling restart will be triggered by patching the pod template annotation."},
	"rollback": {op: services.BulkRollback, verb: "Rollback", says: "This will patch the workload's pod template."},
	"cordon": {
		op: services.BulkCordon, verb: "Cordon",
		says: "Marks the node unschedulable. Running pods stay, but no new pods are scheduled on it until it is uncordoned.",
	},
	"trigger": {op: services.BulkTrigger, verb: "Trigger", says: "Creates a Job from this CronJob's template and runs it now."},
	"suspend": {
		op: services.BulkSuspend, verb: "Suspend",
		says: "Stops this CronJob from creating new Jobs. Scheduled runs are skipped while it is suspended. Running Jobs are not affected.",
	},
	"force-delete": {
		op: services.BulkDelete, title: "Force Delete ", verb: "Force Delete", force: true,
		says: "Bypasses graceful termination. The pod will be removed immediately from the API server regardless of node state.",
	},
	"delete-cascade": {
		op: services.BulkDelete, propagation: metav1.DeletePropagationForeground,
		says: "Deletes the Job and all of its pods. This action cannot be undone.",
	},
	"delete-orphan": {
		op: services.BulkDelete, propagation: metav1.DeletePropagationOrphan,
		says: "Deletes the Job but leaves its pods running. This action cannot be undone.",
	},
}

func actOf(gvr, name string) (act, bool) {
	a, ok := acts[name]
	if name == "resume" && gvr == "batch.v1.cronjobs" {
		a.op = services.BulkUnsuspend
	}
	return a, ok
}

// Actions are those of an object that is open: what its kind allows, in the
// order of its descriptor, but deleting last.
func (s *Shell) Actions(o *Object) []Action {
	if o.Detail.Descriptor == nil {
		return nil
	}
	off, uid := s.Off(o), ""
	if o.Detail.Record != nil {
		uid = o.Detail.Record.UID
	}
	var out []Action
	if o.ID.GVR == Claims {
		a := Action{Name: Browse, Label: "Browse Volume", Off: off}
		if off == "" {
			a.Off = s.refusedHere(Browse, o.ID)
		}
		if a.Off == "" && bodyOf(o).Status.Phase != "Bound" {
			a.Off = "the claim is not bound to a volume"
		}
		out = append(out, a)
	}
	for _, d := range o.Detail.Descriptor.Actions {
		act, ok := actOf(o.ID.GVR, d.Name)
		if !ok {
			continue
		}
		a := Action{Name: d.Name, Label: d.Label, Off: off, Deletes: act.op == services.BulkDelete, uid: uid}
		if off == "" {
			a.Off = s.refusedHere(d.Name, o.ID)
		}
		if a.Off == "" && d.DisabledWhen != "" {
			if cell, _ := o.Detail.Record.Cell(backend.ActionCell(d)); cell.Kind() == realtime.CellBool && cell.Bool() {
				a.Off = d.DisabledReason
			}
		}
		out = append(out, a)
	}
	if CanForward(o.ID.GVR) {
		a := Action{Name: Forward, Label: "Forward Port", Off: cmp.Or(s.NoForwards(), s.away(o))}
		if a.Off == "" {
			a.Off = s.refusedHere(Forward, o.ID)
		}
		out = append(out, a)
	}
	slices.SortStableFunc(out, func(a, b Action) int {
		switch {
		case a.Deletes == b.Deletes:
			return 0
		case b.Deletes:
			return -1
		}
		return 1
	})
	return out
}

// Off is why nothing can be done to an object now, "" if it can.
func (s *Shell) Off(o *Object) string {
	if why := s.Locked(o.ID.GVR); why != "" {
		return why
	}
	return s.away(o)
}

// away is why an object cannot be used now, "" if it can.
func (s *Shell) away(o *Object) string {
	switch phase, message := s.PhaseOf(o); {
	case s.down:
		return "the cluster cannot be reached"
	case phase == detail.Gone:
		return "the object no longer exists"
	case phase == detail.Refused:
		return message
	case phase == detail.Loading:
		return "the object is still being read"
	case o.Detail.Record == nil:
		return "the object is not there"
	}
	return ""
}

// Act is an action that Actions gave, or why it cannot be done any more. It is
// about the object there was then, by its UID.
func (s *Shell) Act(o *Object, a Action) (*Change, string) {
	now := s.Actions(o)
	i := slices.IndexFunc(now, func(b Action) bool { return b.Name == a.Name })
	switch {
	case i < 0:
		return nil, "its kind has no such action"
	case now[i].Off != "":
		return nil, now[i].Off
	case now[i].uid != a.uid:
		return nil, "another object has taken its name"
	}
	act, _ := actOf(o.ID.GVR, a.Name)
	c, ctx := s.change(act.op, o.ID.GVR, []realtime.ObjectKey{{UID: a.uid, Namespace: o.ID.Namespace, Name: o.ID.Name}})
	c.act, c.object = act, o
	c.Propagation, c.Force = cmp.Or(act.propagation, c.Propagation), act.force
	c.ask(ctx)
	return c, ""
}

// AtOnce: there is no question, it is to Run.
func (c *Change) AtOnce() bool { return c.act.atOnce }

// Set: what the user could choose is part of the action.
func (c *Change) Set() bool { return c.act.says != "" }

// Of says whether it is about the object that a page shows.
func (c *Change) Of(o *Object) bool {
	return c.object != nil && o.Detail.Record != nil && c.Objects[0].UID == o.Detail.Record.UID
}

// Wrong is why it cannot be done, as was found out for the question.
func (c *Change) Wrong() string {
	if c.wrong != "" || c.Running || c.Finished {
		return c.wrong
	}
	if why := c.s.Refused(c.id, string(c.Op), c.gvr, c.Objects...); why != "" {
		return strings.ToUpper(why[:1]) + why[1:]
	}
	return ""
}

// Meanwhile says that the replicas were changed since the question.
func (c *Change) Meanwhile() string {
	if c.Op != services.BulkScale || c.object == nil || c.object.Detail.Record == nil {
		return ""
	}
	now := bodyOf(c.object).replicas()
	if now == c.Now {
		return ""
	}
	return "Changed to " + now + " in the cluster since this dialog opened (was " + c.Now + ")."
}

func (c *Change) setRevisions(all []services.RolloutRevision, err error) {
	slices.SortFunc(all, func(a, b services.RolloutRevision) int { return cmp.Compare(b.Revision, a.Revision) })
	c.Revisions = all
	switch {
	case err != nil:
		c.wrong = "The history could not be read: " + cluster.Cause(err)
	case len(all) < 2:
		c.wrong = "There is no earlier revision to go back to"
	default:
		c.Revision = all[1].Revision
	}
}

// body is what the questions need of an object.
type body struct {
	Spec struct {
		Replicas         *int64 `json:"replicas"`
		StorageClassName string `json:"storageClassName"`
		Resources        struct {
			Requests storage `json:"requests"`
		} `json:"resources"`
	} `json:"spec"`
	Status struct {
		Phase    string  `json:"phase"`
		Capacity storage `json:"capacity"`
	} `json:"status"`
}

type storage struct {
	Storage string `json:"storage"`
}

func bodyOf(o *Object) (b body) {
	_ = json.Unmarshal(o.Detail.Record.Object.JSON(), &b) // what cannot be read is left to the user
	return b
}

// replicas is "" for a custom kind that keeps them elsewhere.
func (b body) replicas() string {
	if b.Spec.Replicas == nil {
		return ""
	}
	return strconv.FormatInt(*b.Spec.Replicas, 10)
}

func allowsExpansion(class string) bool {
	var c struct {
		AllowVolumeExpansion bool `json:"allowVolumeExpansion"`
	}
	return yaml.Unmarshal([]byte(class), &c) != nil || c.AllowVolumeExpansion
}
