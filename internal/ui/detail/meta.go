package detail

import (
	"bytes"
	"encoding/json"

	"github.com/Vilsol/klados/internal/realtime"
)

// lastApplied is what kubectl apply keeps of the object in itself: all of it.
const lastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// Pair is a label or an annotation.
type Pair struct{ Key, Value string }

// Pairs are those of an object, in its order.
type Pairs []Pair

func (p *Pairs) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if open, err := d.Token(); err != nil || open != json.Delim('{') {
		return err // null
	}
	*p = Pairs{}
	for d.More() {
		var pair Pair
		key, err := d.Token()
		if err != nil {
			return err
		}
		pair.Key, _ = key.(string)
		if err := d.Decode(&pair.Value); err != nil {
			return err
		}
		*p = append(*p, pair)
	}
	return nil
}

// OwnerRef is an entry of an object's ownerReferences.
type OwnerRef struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Controller bool   `json:"controller"`
}

// Meta is the metadata of an object that a page shows.
type Meta struct {
	Labels      Pairs      `json:"labels"`
	Annotations Pairs      `json:"annotations"`
	Finalizers  []string   `json:"finalizers"`
	Owners      []OwnerRef `json:"ownerReferences"`
}

// MetaOf reads it, without what kubectl apply keeps for itself.
func MetaOf(rec *realtime.Record) Meta {
	var o struct {
		Metadata Meta `json:"metadata"`
	}
	if json.Unmarshal(rec.Object.JSON(), &o) != nil {
		return Meta{} // stored without its JSON
	}
	kept := o.Metadata.Annotations[:0]
	for _, p := range o.Metadata.Annotations {
		if p.Key != lastApplied {
			kept = append(kept, p)
		}
	}
	o.Metadata.Annotations = kept
	return o.Metadata
}
