package realtime

import (
	"bytes"

	"github.com/klauspost/compress/s2"
)

// Packed is a Record's object as a Store keeps it: its JSON, or its JSON
// compressed against a dictionary, which is another object of the Store. The
// zero Packed is no object. Immutable; safe for concurrent use.
type Packed struct {
	b    []byte
	dict *s2.Dict
}

// Plain is raw as it is; raw belongs to the Packed from then on.
func Plain(raw []byte) Packed { return Packed{b: raw} }

// PackedWith is what dict.Encode made of the JSON.
func PackedWith(dict *s2.Dict, b []byte) Packed { return Packed{b: b, dict: dict} }

func (p Packed) None() bool { return p.b == nil }

// Size is how many bytes p holds, but for the dictionary.
func (p Packed) Size() int { return len(p.b) }

// Len is the length of JSON().
func (p Packed) Len() int {
	if p.dict == nil {
		return len(p.b)
	}
	n, _ := s2.DecodedLen(p.b)
	return n
}

// JSON is the object's JSON, nil for none. It may be shared: never write to it.
// It costs some microseconds each time, so ask once.
func (p Packed) JSON() []byte {
	if p.dict == nil {
		return p.b
	}
	raw, err := p.dict.Decode(nil, p.b)
	if err != nil {
		panic("realtime: a packed object does not unpack: " + err.Error())
	}
	return raw
}

// Equal reports whether p and q are the same JSON.
func (p Packed) Equal(q Packed) bool {
	if p.dict == q.dict && bytes.Equal(p.b, q.b) {
		return p.None() == q.None()
	}
	return p.None() == q.None() && p.Len() == q.Len() && bytes.Equal(p.JSON(), q.JSON())
}
