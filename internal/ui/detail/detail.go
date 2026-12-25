// Package detail is what the page of an object shows, without its drawing: its
// tabs, the model of its overview, the state of the object, and what the host
// blocks of a panel read (metadata, related and events; docs/PLUGIN_UI.md
// 4.15). It decides as the web app does (ResourceDetail.svelte,
// lib/plugins/ui/host).
//
// Everything belongs to the UI goroutine (internal/ui/backend).
package detail

import (
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// Phase is how it stands with an object that is followed.
type Phase uint8

const (
	// Loading: nothing is known yet.
	Loading Phase = iota
	Live
	// Behind: there may be news that did not come: the cluster is unreachable,
	// or answers with errors, or is being listed again.
	Behind
	// Gone: it was there, and is not any more.
	Gone
	// Missing: it was not there when it was looked for.
	Missing
	// Refused: the user may not read it, or the cluster does not serve it.
	Refused
)

// Followed is an object by its name, over time: it keeps the last one there
// was.
type Followed struct {
	Record *realtime.Record
	// Replaced: another object took the name while this was followed.
	Replaced bool

	there  bool
	status realtime.Status
}

// See takes in the object as a watch has it now.
func (f *Followed) See(o backend.Object) {
	f.there, f.status = o.Record != nil, o.Status
	if o.Record != nil {
		f.Replaced = f.Replaced || (f.Record != nil && f.Record.UID != o.Record.UID)
		f.Record = o.Record
	}
}

// An outage has the word that the connection has for it, too. Without a connection the
// cluster is disconnected.
const (
	unreachable  = "The cluster is unreachable; showing the last known state"
	disconnected = "The cluster is disconnected; showing the last known state"
)

// State says how it stands, and what to tell the user of it, "" for nothing.
// down: the connection knows that the cluster is unreachable, which a watch
// that nothing comes from does not.
func (f *Followed) State(down bool) (Phase, string) {
	message := f.status.Message
	or := func(text string) string {
		if message == "" || strings.EqualFold(message, "cluster disconnected") {
			return text
		}
		return message
	}
	if down && (f.status.State == realtime.StateDisconnected || f.status.State == realtime.StateError) {
		return Behind, unreachable // why is said of the connection
	}
	switch f.status.State {
	case realtime.StateForbidden:
		return Refused, or("You are not allowed to read this object")
	case realtime.StateUnsupported:
		return Refused, or("The cluster does not serve this kind")
	case realtime.StateInvalidQuery, realtime.StateTooLarge:
		return Refused, message
	case realtime.StateDisconnected:
		return Behind, or(disconnected)
	case realtime.StateError:
		return Behind, or("The cluster returned an error; retrying")
	}
	switch {
	case down:
		return Behind, unreachable
	case f.there && f.status.State != realtime.StateRelisting && f.status.State != realtime.StateUnspecified:
		return Live, ""
	case f.status.State == realtime.StateSyncing, f.status.State == realtime.StateRelisting, f.status.State == realtime.StateUnspecified:
		if f.Record != nil {
			return Behind, ""
		}
		return Loading, ""
	case f.Record != nil:
		return Gone, "This object no longer exists in the cluster"
	}
	return Missing, "Not found"
}

// Absent is why there is nothing to show of the object called name, for a
// place where it would be.
func Absent(p Phase, message, name string) string {
	switch p {
	case Missing, Gone:
		return name + " was not found in the cluster"
	case Behind:
		return "the cluster cannot be reached; this appears as soon as it is back"
	}
	return message
}

// Notice is what to say above what there was of it, "" for nothing.
func Notice(p Phase, message, name string) string {
	if p == Gone {
		return name + " no longer exists in the cluster. This is the last of it."
	}
	return message
}
