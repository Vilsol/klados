package store

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

// Objects that are alike take a small part of their JSON, others no more than
// it, and each comes back as it was, whatever dictionary it was packed with.
func TestPack(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	word := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('a' + rng.IntN(26))
		}
		return string(b)
	}
	like := func(workload string, i int) string {
		return fmt.Sprintf(`{"metadata":{"name":"%s-%d","uid":%q},"spec":{"containers":[{"env":%q,"terminationMessagePath":"/dev/termination-log"}]},"status":{"podIP":"10.0.0.%d"}}`, workload, i, word(30), strings.Repeat(workload, 60), i)
	}
	var p packer
	var raws []string
	var packed []realtime.Packed
	size := func(from int) (raw, kept int) {
		for i := from; i < len(raws); i++ {
			raw, kept = raw+len(raws[i]), kept+packed[i].Size()
		}
		return raw, kept
	}
	add := func(raw string) {
		buf := []byte(raw)
		raws, packed = append(raws, raw), append(packed, p.pack(buf))
		clear(buf)
	}
	for range 4 {
		workload := word(20)
		for i := range 200 {
			add(like(workload, i))
		}
	}
	raw, kept := size(0)
	testza.AssertTrue(t, (kept-packAbove)*4 < raw, "%d bytes of %d", kept, raw)

	from := len(raws)
	for _, s := range []string{`{}`, `{"a":1}`, `"` + word(70_000) + `"`, `"` + strings.Repeat(word(100), 2000) + `"`} {
		for range dictUses + 2 {
			add(s)
		}
	}
	for range 300 {
		add(`"` + word(1000) + `"`)
	}
	raw, kept = size(from)
	testza.AssertTrue(t, kept <= raw, "%d bytes of %d", kept, raw)

	for i, o := range packed {
		if string(o.JSON()) != raws[i] || o.Len() != len(raws[i]) || o.None() {
			t.Fatalf("object %d is not what was packed", i)
		}
		if other := packed[(i+1)%len(packed)]; o.Equal(other) != (raws[i] == raws[(i+1)%len(raws)]) || !o.Equal(realtime.Plain([]byte(raws[i]))) {
			t.Fatalf("object %d is not equal to itself, or to the next", i)
		}
	}
	testza.AssertTrue(t, realtime.Packed{}.None())
	testza.AssertFalse(t, realtime.Packed{}.Equal(realtime.Plain([]byte{})))
}
