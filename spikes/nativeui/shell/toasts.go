package shell

import "time"

// ToastLevel is a toast's kind (packages/ui notification store).
type ToastLevel int

const (
	ToastInfo ToastLevel = iota
	ToastSuccess
	ToastError
)

// ToastTTL is the auto-dismiss delay, the same for every level today.
const ToastTTL = 5 * time.Second

// maxToasts bounds the stack; the oldest goes first.
const maxToasts = 5

// Toast is one notification.
type Toast struct {
	ID      int
	Level   ToastLevel
	Message string
	Details string
	Created time.Time
	// Hovered toasts do not expire (the pointer is on them).
	Hovered bool
}

// Toasts is the queue.
type Toasts struct {
	list []Toast
	next int
}

// Add appends a toast and returns its id.
func (t *Toasts) Add(level ToastLevel, msg, details string, now time.Time) int {
	t.next++
	t.list = append(t.list, Toast{ID: t.next, Level: level, Message: msg, Details: details, Created: now})
	if len(t.list) > maxToasts {
		t.list = t.list[len(t.list)-maxToasts:]
	}
	return t.next
}

// Dismiss removes a toast.
func (t *Toasts) Dismiss(id int) {
	for i, x := range t.list {
		if x.ID == id {
			t.list = append(t.list[:i], t.list[i+1:]...)
			return
		}
	}
}

// SetHovered pauses or resumes a toast's expiry; resuming restarts it.
func (t *Toasts) SetHovered(id int, on bool, now time.Time) {
	for i := range t.list {
		if t.list[i].ID == id {
			t.list[i].Hovered = on
			if !on {
				t.list[i].Created = now
			}
		}
	}
}

// Expire drops toasts older than ToastTTL; it reports whether any went,
// and when the next one is due (zero when none is).
func (t *Toasts) Expire(now time.Time) (changed bool, next time.Time) {
	kept := t.list[:0]
	for _, x := range t.list {
		due := x.Created.Add(ToastTTL)
		if !x.Hovered && !now.Before(due) {
			changed = true
			continue
		}
		if !x.Hovered && (next.IsZero() || due.Before(next)) {
			next = due
		}
		kept = append(kept, x)
	}
	t.list = kept
	return changed, next
}

// List is the toasts, oldest first.
func (t *Toasts) List() []Toast { return t.list }
