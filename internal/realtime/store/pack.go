package store

import (
	"bytes"

	"github.com/klauspost/compress/s2"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/objectjson"
)

const (
	// A dictionary serves at least dictUses objects, so it costs each of them
	// a small part of its size, also when changes come in any order and leave
	// old dictionaries with few objects.
	dictUses = 64
	// The part of its JSON an object may take before a worker looks for
	// another dictionary.
	dictShare = 4
	// The JSON a worker keeps plain before it packs at all: a dictionary is
	// more than a small Store could save.
	packAbove = 64 << 10
	// Buffers above it are not kept for the next object.
	maxScratch = 64 << 10
)

// packer compresses the objects of one ingest worker (section 5.3). Objects
// of one kind are mostly the same text, and a list has those of one workload
// next to each other, so the dictionary is simply an object seen before: the
// first one, then whichever the current one compressed badly. That object
// stays plain and shares its bytes with the dictionary.
type packer struct {
	// Two of the same bytes: the first grows a table of 32 KB for
	// compressing, the second goes with the objects.
	enc, dec       *s2.Dict
	uses           int
	plain          int
	packed, proved []byte

	writer objectjson.Encoder
	raw    []byte
}

// json is the JSON of obj, until the next call.
func (p *packer) json(obj map[string]any) ([]byte, error) {
	raw, err := p.writer.Append(p.raw[:0], obj)
	if err != nil {
		return nil, err
	}
	p.raw = raw
	return raw, nil
}

// pack returns raw packed; raw stays the caller's.
func (p *packer) pack(raw []byte) realtime.Packed {
	if p.plain += len(raw); p.plain < packAbove {
		return realtime.Plain(bytes.Clone(raw))
	}
	defer func() {
		if cap(p.packed) > maxScratch {
			p.raw, p.packed, p.proved = nil, nil, nil
		}
	}()
	if p.enc != nil {
		p.uses++
		p.packed = p.enc.Encode(p.packed, raw)
		var err error
		p.proved, err = p.dec.Decode(p.proved, p.packed)
		if err != nil || !bytes.Equal(p.proved, raw) {
			return realtime.Plain(bytes.Clone(raw))
		}
		if len(p.packed)*dictShare <= len(raw) || p.uses < dictUses && len(p.packed) < len(raw) {
			return realtime.PackedWith(p.dec, bytes.Clone(p.packed))
		}
	}
	// A dictionary begins with a number that is not used here; the space
	// behind it is what s2 asks for not to copy it.
	buf := make([]byte, 1+len(raw), 1+len(raw)+16)
	copy(buf[1:], raw)
	dict := buf
	if len(raw) > s2.MaxDictSize {
		dict = bytes.Clone(buf[:1+s2.MaxDictSize])
	}
	if enc := s2.NewDict(dict); enc != nil {
		p.enc, p.dec, p.uses = enc, s2.NewDict(dict), 0
	}
	return realtime.Plain(buf[1 : 1+len(raw) : 1+len(raw)])
}
