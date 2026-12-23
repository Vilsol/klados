package plugin

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The compiler takes time and memory in the square of a function's size, and
// again for each of its locals: 200 KB with 2,000 of them took 50 seconds and
// 5 GB, and nothing stops it. A module that takes klados down with it does so at
// each start, before anybody can turn it off. The largest function of a plugin
// in Go has 27 KB and 20 locals, in TinyGo 22 KB and 90.
const (
	maxFunctionBytes = 256 << 10
	// maxFunctionWork bounds the bytes of a function times what is live in it.
	maxFunctionWork = 50_000_000
)

var errMalformedWasm = errors.New("malformed")

// checkCompileCost refuses a module with a function that takes too much to
// compile. What it cannot read is for the compiler to refuse.
func checkCompileCost(wasm []byte) error {
	const typeSection, codeSection = 1, 10
	r := wasmReader(wasm[min(8, len(wasm)):])
	widest := uint64(0)
	for len(r) > 0 {
		id := r[0]
		r = r[1:]
		body, err := r.sized()
		if err != nil {
			return nil
		}
		switch id {
		case typeSection:
			widest = body.widestType()
		case codeSection:
			n, _ := body.uint()
			for i := range n {
				fn, err := body.sized()
				if err != nil {
					return nil
				}
				size, live := uint64(len(fn)), fn.locals()+widest
				if size > maxFunctionBytes || live > maxFunctionWork || size*live > maxFunctionWork {
					return fmt.Errorf("function %d of its code is too large to compile: %d bytes with %d locals", i, size, live-widest)
				}
			}
		}
	}
	return nil
}

// functionSizes counts the functions of a module and gives the size of the
// largest one.
func functionSizes(wasm []byte) (count, largest int) {
	const codeSection = 10
	r := wasmReader(wasm[min(8, len(wasm)):])
	for len(r) > 0 {
		id := r[0]
		r = r[1:]
		body, err := r.sized()
		if err != nil {
			return count, largest
		}
		if id != codeSection {
			continue
		}
		n, _ := body.uint()
		for range n {
			fn, err := body.sized()
			if err != nil {
				return count, largest
			}
			count, largest = count+1, max(largest, len(fn))
		}
	}
	return count, largest
}

type wasmReader []byte

func (r *wasmReader) uint() (uint64, error) {
	v, n := binary.Uvarint(*r)
	if n <= 0 {
		return 0, errMalformedWasm
	}
	*r = (*r)[n:]
	return v, nil
}

func (r *wasmReader) take(n uint64) (wasmReader, error) {
	if n > uint64(len(*r)) {
		return nil, errMalformedWasm
	}
	out := (*r)[:n]
	*r = (*r)[n:]
	return out, nil
}

func (r *wasmReader) sized() (wasmReader, error) {
	n, err := r.uint()
	if err != nil {
		return nil, err
	}
	return r.take(n)
}

// widestType is the most parameters and results that a type of the section has:
// a block of that type has as many.
func (r wasmReader) widestType() (widest uint64) {
	n, _ := r.uint()
	for range n {
		if _, err := r.take(1); err != nil {
			return widest
		}
		params, err := r.sized()
		if err != nil {
			return widest
		}
		results, err := r.sized()
		if err != nil {
			return widest
		}
		widest = max(widest, uint64(len(params)+len(results)))
	}
	return widest
}

func (r wasmReader) locals() (count uint64) {
	groups, _ := r.uint()
	for range groups {
		n, err := r.uint()
		if err != nil {
			return count
		}
		if _, err := r.take(1); err != nil {
			return count
		}
		count += min(n, maxFunctionWork)
	}
	return count
}
