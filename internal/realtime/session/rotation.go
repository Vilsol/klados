package session

import (
	"cmp"
	"maps"
	"slices"
)

// The classes of data messages a flush serves.
const (
	classViews = iota
	classWatches
	classTopics
	classRequests
	classStreams
	classPanels
	classCount
)

// rotation shares the credit an Ack frees between everything that has data
// to send: a round robin over the classes, and in each class over its
// subscriptions. A turn passes only when a message went out, so however the
// client's acks and the flushes interleave, whoever waits is served after at
// most one message or batch run of each of the others, and a message too
// large for the credit left keeps its turn until enough was acked.
type rotation struct {
	// The class that goes first.
	class int
	// Per class, the subscription served last.
	last [classCount]uint32
}

// sent passes the turn on after a message of id in class went out.
func (r *rotation) sent(class int, id uint32) {
	r.class = (class + 1) % classCount
	r.last[class] = id
}

// order lists ids in class's order: ascending, starting after the one
// served last.
func (r *rotation) order(class int, ids []uint32) []uint32 {
	slices.Sort(ids)
	i, _ := slices.BinarySearchFunc(ids, r.last[class], func(id, last uint32) int {
		return cmp.Or(cmp.Compare(id, last), -1)
	})
	if i == 0 || i == len(ids) {
		return ids
	}
	return slices.Concat(ids[i:], ids[:i])
}

func keys[T any](m map[uint32]T) []uint32 {
	out := make([]uint32, 0, len(m))
	return slices.AppendSeq(out, maps.Keys(m))
}
