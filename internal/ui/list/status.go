package list

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// Body is what a list shows below its header.
type Body uint8

const (
	// BodyBlank: nothing is known yet, and it is too early to say so.
	BodyBlank Body = iota
	// BodyLoading: rows are on their way; draw placeholders.
	BodyLoading
	BodyRows
	// BodyEmpty: the query matches nothing.
	BodyEmpty
	// BodyStatus: there are no rows, for the reason Status gives.
	BodyStatus
)

// Status is what a list says about its rows.
type Status struct {
	Label string
	// Message is the detail: a tooltip, or the text of BodyStatus.
	Message string
	Tone    Tone
	// Stale: the rows may not be what the cluster has now.
	Stale bool

	state realtime.SourceState
	// blocking: no rows will come until something changes.
	blocking bool
}

const (
	// settle is how long a state must last before the list shows it, unless
	// it is on the way to rows: one that is over at once is never drawn.
	settle = 400 * time.Millisecond
	// quiet is how long an empty list waits before it draws placeholders.
	quiet = 150 * time.Millisecond
)

var (
	computing = regexp.MustCompile(`^computing (\d+) rows?$`)
	waiting   = regexp.MustCompile(`^Filter waits for details: (\d+) of (\d+)$`)
)

// noDetails is why the details of the rows do not load, in the web app's words.
var noDetails = map[realtime.SourceState][2]string{
	realtime.StateError:        {"Details failing", "The cluster returned an error while loading details; trying again"},
	realtime.StateForbidden:    {"Details forbidden", "You are not allowed to read these objects in full"},
	realtime.StateDisconnected: {"Details paused", "The cluster is unreachable; the details load when it is back"},
	realtime.StateTooLarge:     {"Details too large", "The objects are too large to keep in full"},
}

// statusOf puts st into words.
func statusOf(st realtime.Status) Status {
	s := Status{state: st.State, Message: st.Message, Tone: Neutral}
	bad := func(label, message string, tone Tone, blocking bool) {
		s.Label, s.Tone, s.Stale, s.blocking = label, tone, true, blocking
		if s.Message == "" {
			s.Message = message
		}
	}
	switch st.State {
	case realtime.StateLive:
		s.Label, s.Tone = "Live", OK
	case realtime.StatePartial:
		s.Label, s.Tone = "Partial", Warn
	case realtime.StatePolling:
		s.Label, s.Tone = "Polling", Info
		if s.Message == "" {
			s.Message = "This API cannot be watched; it is listed again from time to time"
		}
	case realtime.StateSyncing:
		s.Label, s.Tone = "Syncing…", Info
		if m := computing.FindStringSubmatch(st.Message); m != nil {
			n, _ := strconv.Atoi(m[1])
			s.Label = "Computing " + Count(n) + " rows…"
		} else if m := waiting.FindStringSubmatch(st.Message); m != nil {
			done, _ := strconv.Atoi(m[1])
			all, _ := strconv.Atoi(m[2])
			s.Label = "Filter waits for details " + Count(done) + " of " + Count(all)
			s.Message = "The filter reads columns that load with the details; what matches appears as they arrive"
		} else if loaded := max(int(st.Loaded), st.Synced); st.Expected > 0 {
			s.Label = "Syncing " + Count(min(loaded, int(st.Expected))) + " of " + Count(int(st.Expected))
		} else if loaded > 0 {
			s.Label = "Syncing " + Count(loaded) + "…"
		}
	case realtime.StateRelisting:
		bad("Relisting…", "Reading the list from the cluster again", Info, false)
	case realtime.StateDisconnected:
		if strings.EqualFold(s.Message, "cluster disconnected") {
			s.Message = "" // the label says it
		}
		bad("Cluster unreachable", "The list goes on by itself once the cluster answers", Bad, false)
	case realtime.StateError:
		bad("Error", "The cluster returned an error; trying again", Bad, false)
	case realtime.StateForbidden:
		bad("Forbidden", "You are not allowed to list these objects", Bad, true)
	case realtime.StateUnsupported:
		bad("Unsupported", "The cluster does not serve this kind", Warn, true)
	case realtime.StateTooLarge:
		bad("Too large", "Too many objects to keep; select fewer namespaces", Warn, true)
	case realtime.StateInvalidQuery:
		bad("Invalid filter", "", Bad, true)
	default:
		s.Label = "Connecting…"
	}
	if s.Stale || st.State == realtime.StateSyncing || st.State == realtime.StateUnspecified {
		return s
	}
	d, rows := st.Details, s
	switch {
	case d.State != realtime.StateUnspecified && d.State != realtime.StateSyncing && d.State != realtime.StateLive:
		why, ok := noDetails[d.State]
		if !ok {
			why = [2]string{"Details not loading", "The lists that bring the details do not load"}
		}
		s.Label, s.Message, s.Tone = why[0], cmp.Or(d.Message, why[1]), Warn
	case d.Pending > 0 && d.OnDemand:
		s.Label, s.Message, s.Tone = "Details not loaded", "Columns that need the whole object load on demand: with Load details, or when you sort or filter by one", Neutral
	case d.Pending > 0:
		s.Label, s.Message, s.Tone = "Loading details "+Count(int(d.Loaded))+" of "+Count(int(d.Loaded+d.Pending)), "The rows are complete; the columns that need the whole object are filling in", Info
	default:
		return s
	}
	if st.State != realtime.StateLive {
		s.Label = rows.Label + " · " + s.Label
		if rows.Message != "" {
			s.Message += ". " + rows.Message
		}
		if rows.Tone == Warn {
			s.Tone = Warn
		}
	}
	return s
}

// atOnce: states drawn without waiting for settle.
func atOnce(s realtime.SourceState) bool {
	switch s {
	case realtime.StateSyncing, realtime.StateLive, realtime.StatePartial, realtime.StatePolling, realtime.StateInvalidQuery:
		return true
	}
	return false
}

// loaded: the rows are all there is.
func loaded(s realtime.SourceState) bool {
	return s == realtime.StateLive || s == realtime.StatePartial || s == realtime.StatePolling
}

// setStatus takes the source's status, to be shown when it settled.
func (t *Table) setStatus(st realtime.Status, now time.Time) {
	t.format.details = st.Details
	s := statusOf(st)
	if loaded(st.State) {
		t.complete = true
	}
	if atOnce(st.State) || st.State == t.shown.state {
		t.shown, t.coming = s, Status{}
		return
	}
	if t.coming.Label == "" || t.coming.state != st.State {
		t.comingAt = now.Add(settle)
	}
	t.coming = s
	t.settleStatus(now)
}

func (t *Table) settleStatus(now time.Time) {
	if t.coming.Label != "" && !now.Before(t.comingAt) {
		t.shown, t.coming = t.coming, Status{}
	}
}

// Status is what to say about the rows now.
func (t *Table) Status() Status { return t.shown }

// Body is what to draw now.
func (t *Table) Body() Body {
	switch {
	case t.total > 0:
		return BodyRows
	case t.shown.blocking, t.shown.state == realtime.StateDisconnected, t.shown.state == realtime.StateError:
		return BodyStatus
	case t.answered && t.complete:
		return BodyEmpty
	case t.now.Before(t.openedAt.Add(quiet)):
		return BodyBlank
	}
	return BodyLoading
}

// Count is n with thousands separators.
func Count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
