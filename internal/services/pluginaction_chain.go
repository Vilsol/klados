package services

import (
	"context"
	"errors"
)

// Actions that one click does one after the other (onSuccess.run; docs/PLUGIN_UI.md,
// 4.10.7). Each is an action like every other, with a request, checks and an undo of
// its own. Only the question is one for all: it comes before the first, and says all
// of them, so nothing begins unless each could be done. What follows is held to what
// was asked, or, where no question was needed, to what it was at the click.

// checkNext checks all that follows c. unasked: the user has not been asked yet.
func (s *PluginService) checkNext(ctx context.Context, req *ActionRequest, c *checkedAction, unasked bool) error {
	for ; c.act.Then != nil; c = c.next {
		r := *req
		r.Action = c.act.Then.K
		next, err := s.checkAction(ctx, &r, &actionOffer{at: c.at, shown: c.shown, unasked: unasked}, nil)
		if err != nil {
			e, ok := errors.AsType[*ActionRefusal](err)
			if !ok {
				return err
			}
			return &ActionRefusal{Code: e.Code, Message: "what follows it cannot be done, so nothing was: " + leftWhy(err), Fields: e.Fields}
		}
		c.next = next
	}
	return nil
}

// offer is what a question about c, or the actions that follow it, are held to.
func (c *checkedAction) offer() *actionOffer {
	o := &actionOffer{at: c.at, shown: c.shown, token: c.token(), undo: c.undoOf, key: c.act.K, rows: c.tokens}
	if c.next != nil {
		o.next = c.next.offer()
	}
	return o
}

// holds: c is what was offered, with all that follows.
func (o *actionOffer) holds(c *checkedAction) bool {
	for ; o != nil && c != nil; o, c = o.next, c.next {
		if o.token != c.token() {
			return false
		}
	}
	return o == nil && c == nil
}

// goesOn is what the click goes on with after c, which was done: as it was offered,
// if it was.
func (c *checkedAction) goesOn(offered *actionOffer) *actionOffer {
	next := c.next.offer()
	if offered != nil && offered.next != nil {
		next = offered.next
	}
	next.did = c.did()
	return next
}

// afterwards is the result of an action that followed another, which did that.
func afterwards(did string, res ActionResult) ActionResult {
	switch res.Status {
	case ActionRefused, ActionFailed:
		res.Message = did + ". What was to follow was not done: " + res.Message
	case ActionUncertain:
		res.Message = did + ". What follows it may have taken effect: " + res.Message
	}
	return res
}
