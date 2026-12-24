package objectjson

import (
	"bytes"
	"fmt"
	"io"
)

// Items splits a list of objects into its items as it arrives, by their
// brackets alone: whoever decodes an item finds what is wrong inside it.
type Items struct {
	r       io.Reader
	buf     []byte
	at, end int
	some    bool
}

// NewItems reads the list whose "[" was the last that was read of r.
func NewItems(r io.Reader) *Items { return &Items{r: r, buf: make([]byte, 256<<10)} }

// Rest is what follows the list, once Next has returned its end.
func (it *Items) Rest() io.Reader {
	return io.MultiReader(bytes.NewReader(it.buf[it.at:it.end]), it.r)
}

// Next puts the next item into buf, which it grows if it has to; nil is the
// end of the list.
func (it *Items) Next(buf []byte) ([]byte, error) {
	c, err := it.next()
	if err == nil && it.some && c == ',' {
		it.at++
		if c, err = it.next(); c == ']' {
			c = ','
		}
	} else if err == nil && it.some && c != ']' {
		return nil, fmt.Errorf("json: unexpected %q after an item", c)
	}
	switch {
	case err != nil:
		return nil, err
	case c == ']':
		it.at++
		return nil, nil
	case c != '{':
		return nil, fmt.Errorf("json: unexpected %q where an item begins", c)
	}
	depth, text := 0, false
	for i := it.at; ; i++ {
		if i == it.end {
			i -= it.at
			if err := it.more(); err != nil {
				return nil, err
			}
			i += it.at
		}
		if text {
			quote := bytes.IndexByte(it.buf[i:it.end], '"')
			if quote < 0 {
				i = it.end - 1
				continue
			}
			i += quote
			from := i
			for it.buf[from-1] == '\\' {
				from--
			}
			text = (i-from)%2 == 1
			continue
		}
		switch it.buf[i] {
		case '"':
			text = true
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				buf = append(buf[:0], it.buf[it.at:i+1]...)
				it.at, it.some = i+1, true
				return buf, nil
			}
		}
	}
}

// next returns the next byte that is no white space, without passing it.
func (it *Items) next() (byte, error) {
	for {
		for ; it.at < it.end; it.at++ {
			switch c := it.buf[it.at]; c {
			case ' ', '\t', '\r', '\n':
			default:
				return c, nil
			}
		}
		if err := it.more(); err != nil {
			return 0, err
		}
	}
}

// more reads on, and moves what is not passed yet to the front.
func (it *Items) more() error {
	it.end, it.at = copy(it.buf, it.buf[it.at:it.end]), 0
	if it.end == len(it.buf) {
		it.buf = append(it.buf, make([]byte, len(it.buf))...)
	}
	for range 100 {
		n, err := it.r.Read(it.buf[it.end:])
		it.end += n
		switch {
		case n > 0:
			return nil
		case err == io.EOF:
			return io.ErrUnexpectedEOF
		case err != nil:
			return err
		}
	}
	return io.ErrNoProgress
}
