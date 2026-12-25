package services

import (
	"context"
	"sync"
	"time"
)

// One user action runs once. The client names it with an id of its own (the
// invocation), which is remembered after it ran: a retry, or the same request
// twice, gets the first one's answer. A second click has another id, so while
// an action runs, and for doubleClick after it began, the same action is
// refused.

const (
	// actionMemory is how long an invocation is remembered after it ended,
	// and how long a confirmation waits for the user.
	actionMemory = 10 * time.Minute
	doubleClick  = 500 * time.Millisecond
	// maxActions bounds what is remembered, and maxPerClient one client's
	// part of it. A question keeps the panel's state, so there are few.
	maxActions   = 4096
	maxPerClient = 1024
	maxOffers    = 64
	// maxPreviews is how many a client may have made at a time.
	maxPreviews = 4
)

type invocationState int

const (
	invocationRunning invocationState = iota
	// invocationOffered: the user is asked to confirm it.
	invocationOffered
	invocationDone
)

type invocation struct {
	id     string
	client string
	what   string // digest of the request, without the confirmation
	state  invocationState
	// done is closed when a running invocation is not running any more.
	done   chan struct{}
	offer  *actionOffer
	result ActionResult
	since  time.Time
	// subject is set once it acts.
	subject string
	started time.Time
	// undo reverts what it did; set before it is done, nil when nothing does.
	undo *patchUndo
	// next is what the click goes on with, once.
	next *actionOffer
}

type invocations struct {
	now func() time.Time

	mu   sync.Mutex
	byID map[string]*invocation
	// previews counts those under way, by client.
	previews map[string]int
}

func newInvocations(now func() time.Time) *invocations {
	return &invocations{now: now, byID: map[string]*invocation{}, previews: map[string]int{}}
}

// begin claims the invocation for its caller, who must end it, or answers it.
func (v *invocations) begin(ctx context.Context, req *ActionRequest) (*invocation, *ActionResult) {
	what := req.digest()
	v.mu.Lock()
	v.forget()
	inv := v.byID[req.Invocation]
	switch {
	case inv == nil:
		if len(v.byID) >= maxActions && !v.dropOffer() || v.count(func(o *invocation) bool { return o.client == req.Client }) >= maxPerClient {
			v.mu.Unlock()
			return nil, refused(RefusedBusy, "too many plugin actions were started; try again in a while")
		}
		inv = &invocation{id: req.Invocation, client: req.Client, what: what, done: make(chan struct{}), since: v.now()}
		v.byID[inv.id] = inv
		v.mu.Unlock()
		return inv, nil
	case inv.what != what:
		v.mu.Unlock()
		return nil, refused(RefusedInvalid, "the invocation id was used for another action")
	case inv.state == invocationOffered && req.Confirms == inv.offer.id:
		inv.state, inv.done = invocationRunning, make(chan struct{})
		v.mu.Unlock()
		return inv, nil
	case inv.state != invocationRunning:
		defer v.mu.Unlock()
		return nil, new(inv.result)
	}
	done := inv.done
	v.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return nil, &ActionResult{Status: ActionUncertain, Message: "the action is still running"}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return nil, new(inv.result)
}

// start marks that inv acts now. False: the same action was started by
// another click just before.
func (v *invocations) start(inv *invocation, subject string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	for _, o := range v.byID {
		if o != inv && o.subject == subject && (o.state == invocationRunning || now.Sub(o.started) < doubleClick) {
			return false
		}
	}
	inv.subject, inv.started = subject, now
	return true
}

// end records the outcome. Only what acted, or waits for the user, is kept: a
// refusal did nothing, so it may be tried again.
func (v *invocations) end(inv *invocation, res ActionResult, offer *actionOffer) {
	v.mu.Lock()
	defer v.mu.Unlock()
	inv.result, inv.offer, inv.since = res, offer, v.now()
	switch {
	case offer != nil:
		inv.state = invocationOffered
		if v.count(func(o *invocation) bool { return o.state == invocationOffered }) > maxOffers {
			v.dropOffer()
		}
	case inv.subject != "" && res.Status != ActionRefused:
		inv.state = invocationDone
	default:
		delete(v.byID, inv.id)
	}
	close(inv.done)
}

func (v *invocations) forget() {
	now := v.now()
	for id, inv := range v.byID {
		if inv.state != invocationRunning && now.Sub(inv.since) >= actionMemory {
			delete(v.byID, id)
		}
		if inv.state == invocationDone && inv.undo != nil && now.After(inv.undo.until) {
			inv.undo = nil
		}
	}
}

// undoable is what reverts the invocation that req undoes, while it may be, for
// the client that did it.
func (v *invocations) undoable(req *ActionRequest) *patchUndo {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.forget()
	if inv := v.byID[req.Undoes]; inv != nil && inv.state == invocationDone && inv.client == req.Client {
		return inv.undo
	}
	return nil
}

// follows is what req goes on with after another action of the same client, once.
func (v *invocations) follows(req *ActionRequest) *actionOffer {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.forget()
	inv := v.byID[req.After]
	if inv == nil || inv.state != invocationDone || inv.client != req.Client || inv.next == nil || inv.next.key != req.Action {
		return nil
	}
	next := inv.next
	inv.next = nil
	return next
}

// question is the one that req confirms, if it still waits for its answer.
func (v *invocations) question(req *ActionRequest) *actionOffer {
	what := req.digest()
	v.mu.Lock()
	defer v.mu.Unlock()
	v.forget()
	if inv := v.byID[req.Invocation]; inv != nil && inv.what == what && inv.state == invocationOffered && inv.offer.id == req.Confirms {
		return inv.offer
	}
	return nil
}

// previewed holds the question to what the user was shown of it.
// step is the part of it that this was about: the offer, or what follows.
func (v *invocations) previewed(req *ActionRequest, offer, step *actionOffer, held []heldValue) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if inv := v.byID[req.Invocation]; inv != nil && inv.state == invocationOffered && inv.offer == offer {
		step.held, step.previewed = held, true
	}
}

func (v *invocations) beginPreview(client string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.previews[client] >= maxPreviews {
		return false
	}
	v.previews[client]++
	return true
}

func (v *invocations) endPreview(client string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.previews[client]--; v.previews[client] == 0 {
		delete(v.previews, client)
	}
}

func (v *invocations) count(of func(*invocation) bool) (n int) {
	for _, inv := range v.byID {
		if of(inv) {
			n++
		}
	}
	return n
}

// dropOffer makes room by dropping the oldest question: confirming it asks
// again, where forgetting what ran could run it twice.
func (v *invocations) dropOffer() bool {
	var oldest *invocation
	for _, inv := range v.byID {
		if inv.state == invocationOffered && (oldest == nil || inv.since.Before(oldest.since)) {
			oldest = inv
		}
	}
	if oldest == nil {
		return false
	}
	delete(v.byID, oldest.id)
	return true
}
