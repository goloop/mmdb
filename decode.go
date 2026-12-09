package mmdb

import (
	"encoding/binary"
	"errors"
	"math"
	"math/big"
	"unicode/utf8"
)

// Data types of the format.
const (
	typeExtended  = 0
	typePointer   = 1
	typeString    = 2
	typeDouble    = 3
	typeBytes     = 4
	typeUint16    = 5
	typeUint32    = 6
	typeMap       = 7
	typeInt32     = 8
	typeUint64    = 9
	typeUint128   = 10
	typeArray     = 11
	typeContainer = 12
	typeEnd       = 13
	typeBool      = 14
	typeFloat     = 15
)

// Decoding limits for one lookup.
const (
	maxDepth  = 32
	maxValues = 1 << 16
	maxBytes  = 16 << 20
)

var (
	errBounds    = errors.New("value out of bounds")
	errType      = errors.New("unknown or misplaced type")
	errSize      = errors.New("invalid size for type")
	errPointer   = errors.New("pointer to a pointer")
	errCycle     = errors.New("value contains itself")
	errUTF8      = errors.New("string is not valid UTF-8")
	errDuplicate = errors.New("duplicate map key")
)

// budget counts what one lookup may produce.
type budget struct {
	values int
	bytes  int
}

func newBudget() budget { return budget{values: maxValues, bytes: maxBytes} }

func (b *budget) take(values, n int) error {
	b.values -= values
	b.bytes -= n
	if b.values < 0 || b.bytes < 0 {
		return ErrLimit
	}
	return nil
}

// decoder reads values of one section; pointers are relative to its start.
// open holds the payload offsets of the containers being decoded, so a
// container that contains itself is found.
type decoder struct {
	buf    []byte
	budget budget
	open   [maxDepth]int
	nopen  int
}

// enter records that the container at payload off is being decoded.
func (d *decoder) enter(off int) error {
	for _, o := range d.open[:d.nopen] {
		if o == off {
			return errCycle
		}
	}
	if d.nopen == len(d.open) {
		return ErrLimit
	}
	d.open[d.nopen] = off
	d.nopen++
	return nil
}

func (d *decoder) leave() { d.nopen-- }

// header reads the control byte(s) at off and returns the type, the size
// (for a pointer, the target) and the offset of the payload.
func (d *decoder) header(off int) (typ int, size int, next int, err error) {
	if off < 0 || off >= len(d.buf) {
		return 0, 0, 0, errBounds
	}
	ctrl := d.buf[off]
	off++
	typ = int(ctrl >> 5)
	if typ == typePointer {
		ss := int(ctrl>>3) & 3
		n := ss + 1
		if off+n > len(d.buf) {
			return 0, 0, 0, errBounds
		}
		b := d.buf[off : off+n]
		var p int
		v := int(ctrl & 7)
		switch ss {
		case 0:
			p = v<<8 | int(b[0])
		case 1:
			p = (v<<16 | int(b[0])<<8 | int(b[1])) + 2048
		case 2:
			p = (v<<24 | int(b[0])<<16 | int(b[1])<<8 | int(b[2])) + 526336
		default:
			p = int(binary.BigEndian.Uint32(b))
		}
		return typePointer, p, off + n, nil
	}
	if typ == typeExtended {
		if off >= len(d.buf) {
			return 0, 0, 0, errBounds
		}
		ext := int(d.buf[off])
		off++
		typ = 7 + ext
		if ext == 0 || typ > typeFloat {
			return 0, 0, 0, errType
		}
	}
	size = int(ctrl & 0x1f)
	if size >= 29 {
		n := size - 28
		if off+n > len(d.buf) {
			return 0, 0, 0, errBounds
		}
		b := d.buf[off : off+n]
		switch n {
		case 1:
			size = 29 + int(b[0])
		case 2:
			size = 285 + (int(b[0])<<8 | int(b[1]))
		default:
			size = 65821 + (int(b[0])<<16 | int(b[1])<<8 | int(b[2]))
		}
		off += n
	}
	return typ, size, off, nil
}

// resolve follows a pointer at off, if there is one, and returns the header
// of the value it designates. after is the offset just past the original
// value when it is a pointer or a scalar, and -1 for a container read in
// place, whose end is known only once it has been walked.
func (d *decoder) resolve(off int) (typ, size, payload, after int, err error) {
	typ, size, payload, err = d.header(off)
	if err != nil {
		return
	}
	if typ == typePointer {
		after = payload
		typ, size, payload, err = d.header(size)
		if err == nil && typ == typePointer {
			err = errPointer
		}
		if err == nil {
			err = d.fits(typ, size, payload)
		}
		return
	}
	if err = d.fits(typ, size, payload); err != nil {
		return
	}
	switch typ {
	case typeMap, typeArray:
		after = -1
	case typeBool:
		after = payload
	default:
		after = payload + size
	}
	return
}

// fits checks the representation of a selected value before any caller
// interprets its type or slices its payload.
func (d *decoder) fits(typ, size, payload int) error {
	switch typ {
	case typeMap, typeArray:
		return nil
	case typeBool:
		if size > 1 {
			return errSize
		}
		return nil
	case typeDouble:
		if size != 8 {
			return errSize
		}
	case typeFloat:
		if size != 4 {
			return errSize
		}
	case typeUint16:
		if size > 2 {
			return errSize
		}
	case typeUint32, typeInt32:
		if size > 4 {
			return errSize
		}
	case typeUint64:
		if size > 8 {
			return errSize
		}
	case typeUint128:
		if size > 16 {
			return errSize
		}
	case typeContainer, typeEnd:
		return errType
	}
	if size > len(d.buf)-payload {
		return errBounds
	}
	return nil
}

// skip returns the offset just past the value at off without following
// pointers into it.
func (d *decoder) skip(off, depth int) (int, error) {
	if err := d.budget.take(1, 0); err != nil {
		return 0, err
	}
	typ, size, payload, err := d.header(off)
	if err != nil {
		return 0, err
	}
	switch typ {
	case typePointer:
		return payload, nil
	case typeMap, typeArray:
		return d.skipContainer(typ, size, payload, depth)
	case typeBool:
		return payload, nil
	}
	if payload+size > len(d.buf) {
		return 0, errBounds
	}
	return payload + size, nil
}

func (d *decoder) skipContainer(typ, size, off, depth int) (int, error) {
	if depth >= maxDepth {
		return 0, ErrLimit
	}
	n := size
	if typ == typeMap {
		n *= 2
	}
	if n > d.budget.values {
		return 0, ErrLimit
	}
	var err error
	for i := 0; i < n; i++ {
		if off, err = d.skip(off, depth+1); err != nil {
			return 0, err
		}
	}
	return off, nil
}

// value decodes the value at off into a Go value and returns it with the
// offset just past it.
func (d *decoder) value(off, depth int) (any, int, error) {
	if depth >= maxDepth {
		return nil, 0, ErrLimit
	}
	typ, size, payload, after, err := d.resolve(off)
	if err != nil {
		return nil, 0, err
	}
	if err := d.budget.take(1, 0); err != nil {
		return nil, 0, err
	}
	switch typ {
	case typeMap:
		if err := d.enter(payload); err != nil {
			return nil, 0, err
		}
		defer d.leave()
		m := make(map[string]any, min(size, 64))
		p := payload
		for i := 0; i < size; i++ {
			keyBytes, next, err := d.stringBytes(p, errType)
			if err != nil {
				return nil, 0, err
			}
			key := string(keyBytes)
			if _, dup := m[key]; dup {
				return nil, 0, errDuplicate
			}
			v, next, err := d.value(next, depth+1)
			if err != nil {
				return nil, 0, err
			}
			m[key] = v
			p = next
		}
		if after < 0 {
			after = p
		}
		return m, after, nil
	case typeArray:
		if err := d.enter(payload); err != nil {
			return nil, 0, err
		}
		defer d.leave()
		a := make([]any, 0, min(size, 64))
		p := payload
		for i := 0; i < size; i++ {
			v, next, err := d.value(p, depth+1)
			if err != nil {
				return nil, 0, err
			}
			a = append(a, v)
			p = next
		}
		if after < 0 {
			after = p
		}
		return a, after, nil
	}
	v, err := d.scalar(typ, size, payload)
	return v, after, err
}

// stringMap decodes the map at off into a map of strings. It fails with
// ErrType at the first value that is not a string, before decoding further.
func (d *decoder) stringMap(off, depth int) (map[string]string, error) {
	if depth >= maxDepth {
		return nil, ErrLimit
	}
	typ, size, payload, _, err := d.resolve(off)
	if err != nil {
		return nil, err
	}
	if typ != typeMap {
		return nil, ErrType
	}
	if size > 0 && depth+1 >= maxDepth {
		return nil, ErrLimit
	}
	if err := d.budget.take(1, 0); err != nil {
		return nil, err
	}
	if err := d.enter(payload); err != nil {
		return nil, err
	}
	defer d.leave()
	m := make(map[string]string, min(size, 64))
	p := payload
	for i := 0; i < size; i++ {
		keyBytes, next, err := d.stringBytes(p, errType)
		if err != nil {
			return nil, err
		}
		key := string(keyBytes)
		if _, dup := m[key]; dup {
			return nil, errDuplicate
		}
		s, next, err := d.str(next)
		if err != nil {
			return nil, err
		}
		m[key] = s
		p = next
	}
	return m, nil
}

// scalar decodes a scalar whose size and bounds have been checked by resolve.
func (d *decoder) scalar(typ, size, off int) (any, error) {
	if typ == typeBool {
		return size == 1, nil
	}
	b := d.buf[off : off+size]
	switch typ {
	case typeString:
		if err := d.budget.take(0, size); err != nil {
			return nil, err
		}
		if !utf8.Valid(b) {
			return nil, errUTF8
		}
		return string(b), nil
	case typeBytes:
		if err := d.budget.take(0, size); err != nil {
			return nil, err
		}
		return append([]byte(nil), b...), nil
	case typeDouble:
		return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
	case typeFloat:
		return math.Float32frombits(binary.BigEndian.Uint32(b)), nil
	case typeUint16, typeUint32, typeUint64:
		var x uint64
		for _, c := range b {
			x = x<<8 | uint64(c)
		}
		return x, nil
	case typeInt32:
		var x uint32
		for _, c := range b {
			x = x<<8 | uint32(c)
		}
		if size == 4 {
			return int64(int32(x)), nil
		}
		return int64(x), nil
	case typeUint128:
		return new(big.Int).SetBytes(b), nil
	}
	return nil, errType
}

// str returns a string owned by the caller.
func (d *decoder) str(off int) (string, int, error) {
	b, next, err := d.stringBytes(off, ErrType)
	return string(b), next, err
}

// stringBytes borrows a string from the section while the reader is locked.
// A non-string is a malformed map key or a mismatch with the requested type.
func (d *decoder) stringBytes(off int, wrongType error) ([]byte, int, error) {
	typ, size, payload, after, err := d.resolve(off)
	if err != nil {
		return nil, 0, err
	}
	if typ != typeString {
		return nil, 0, wrongType
	}
	if err := d.budget.take(1, size); err != nil {
		return nil, 0, err
	}
	b := d.buf[payload : payload+size]
	if !utf8.Valid(b) {
		return nil, 0, errUTF8
	}
	return b, after, nil
}

// find follows path through nested maps from the value at off and returns
// the offset of the value found, or found false when a key is missing. The
// maps passed through stay open, so the value found cannot contain them.
func (d *decoder) find(off int, path []string) (int, bool, error) {
	for depth, key := range path {
		if depth >= maxDepth {
			return 0, false, ErrLimit
		}
		typ, size, payload, _, err := d.resolve(off)
		if err != nil {
			return 0, false, err
		}
		if typ != typeMap {
			return 0, false, ErrType
		}
		if err := d.budget.take(1, 0); err != nil {
			return 0, false, err
		}
		if err := d.enter(payload); err != nil {
			return 0, false, err
		}
		p := payload
		hit := false
		for i := 0; i < size; i++ {
			b, next, err := d.stringBytes(p, errType)
			if err != nil {
				return 0, false, err
			}
			if string(b) == key {
				off, hit = next, true
				break
			}
			if p, err = d.skip(next, depth+1); err != nil {
				return 0, false, err
			}
		}
		if !hit {
			return 0, false, nil
		}
	}
	if len(path) >= maxDepth {
		return 0, false, ErrLimit
	}
	return off, true, nil
}
