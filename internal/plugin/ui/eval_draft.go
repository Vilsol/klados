package ui

import (
	"fmt"

	"sigs.k8s.io/yaml"
)

// Draft is the object that a createForm's inputs come to (4.11), as YAML: what
// the create dialog shows, and what it sends once the user says so. The template
// proposes it, nothing more.
type Draft struct {
	GVR string `json:"gvr"`
	// Rev is the inputRev of the values that it was made of.
	Rev  int    `json:"rev"`
	YAML string `json:"yaml,omitzero"`
	// Masked: values that were typed as sensitive stand as "•••" in it, so it is
	// there to be read only.
	Masked bool `json:"masked,omitzero"`
	// Error is why there is none.
	Error string `json:"error,omitzero"`
}

// maxDraft bounds the text of a draft in the model.
const maxDraft = 256 << 10

// draft makes the object of the submit n, with the values of r.
func (ev *ev) draft(n *pnode, r *formRun) *Draft {
	if n == nil || ev.t.Slot != "createForm" {
		return nil
	}
	f := n.child("apply").get("object")
	d := &Draft{GVR: f.expr.Target, Rev: r.rev, Masked: f.expr.Secret}
	s := r.s
	if d.Masked {
		s = s.blind()
	}
	x := ev.eval(f.expr, s)
	obj, ok := x.v.(map[string]any)
	switch {
	case x.st == stPending:
		d.Error = "Something that the object is made of is still loading."
		return d
	case !x.ok():
		d.Error = ev.out(x.msg)
		return d
	case !ok:
		d.Error = "The template makes no object."
		return d
	}
	if err := f.expr.CheckObject(obj); err != nil {
		d.Error = ev.out(err.Error())
		return d
	}
	exact, err := exactJSON(obj)
	if err != nil {
		d.Error = ev.out(err.Error())
		return d
	}
	text, err := yaml.Marshal(exact)
	if err != nil {
		d.Error = ev.out(err.Error())
		return d
	}
	if len(text) > maxDraft || ev.bytes+jsonLen(string(text)) > MaxModelBytes-modelSlack {
		d.Error = fmt.Sprintf("The object is larger than %d KiB, too large to be shown here.", maxDraft>>10)
		return d
	}
	d.YAML = ev.outLimit(string(text), maxDraft)
	return d
}
