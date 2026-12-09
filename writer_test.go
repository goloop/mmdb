package mmdb

import (
	"encoding/binary"
	"math"
	"math/big"
	"net/netip"
	"sort"
)

// This file builds small databases for the tests.

type (
	u16  uint16
	u32  uint32
	i32  int32
	f32  float32
	ptr  int // a pointer to a data section offset
	raw  []byte
	ext  struct{ typ, size int } // a bare header of any type, for broken data
	pair struct {
		k any // string or ptr
		v any
	}
	ordered []pair // a map with keys in a given order, possibly pointers
)

func ctrl(b []byte, typ, size int) []byte {
	var sizeBits int
	var extra []byte
	switch {
	case size < 29:
		sizeBits = size
	case size < 285:
		sizeBits, extra = 29, []byte{byte(size - 29)}
	case size < 65821:
		s := size - 285
		sizeBits, extra = 30, []byte{byte(s >> 8), byte(s)}
	default:
		s := size - 65821
		sizeBits, extra = 31, []byte{byte(s >> 16), byte(s >> 8), byte(s)}
	}
	if typ <= 7 {
		b = append(b, byte(typ<<5|sizeBits))
	} else {
		b = append(b, byte(sizeBits), byte(typ-7))
	}
	return append(b, extra...)
}

func encode(b []byte, v any) []byte {
	switch x := v.(type) {
	case string:
		return append(ctrl(b, typeString, len(x)), x...)
	case raw:
		return append(ctrl(b, typeBytes, len(x)), x...)
	case float64:
		b = ctrl(b, typeDouble, 8)
		return binary.BigEndian.AppendUint64(b, math.Float64bits(x))
	case f32:
		b = ctrl(b, typeFloat, 4)
		return binary.BigEndian.AppendUint32(b, math.Float32bits(float32(x)))
	case u16:
		return appendUint(b, typeUint16, uint64(x))
	case u32:
		return appendUint(b, typeUint32, uint64(x))
	case uint64:
		return appendUint(b, typeUint64, x)
	case int:
		return appendUint(b, typeUint64, uint64(x))
	case i32:
		b = ctrl(b, typeInt32, 4)
		return binary.BigEndian.AppendUint32(b, uint32(x))
	case *big.Int:
		v := x.Bytes()
		return append(ctrl(b, typeUint128, len(v)), v...)
	case bool:
		n := 0
		if x {
			n = 1
		}
		return ctrl(b, typeBool, n)
	case []any:
		b = ctrl(b, typeArray, len(x))
		for _, e := range x {
			b = encode(b, e)
		}
		return b
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b = ctrl(b, typeMap, len(x))
		for _, k := range keys {
			b = encode(encode(b, k), x[k])
		}
		return b
	case ordered:
		b = ctrl(b, typeMap, len(x))
		for _, p := range x {
			b = encode(encode(b, p.k), p.v)
		}
		return b
	case ptr:
		p := int(x)
		switch {
		case p < 2048:
			return append(b, byte(0x20|(p>>8)&7), byte(p))
		case p < 526336:
			q := p - 2048
			return append(b, byte(0x28|(q>>16)&7), byte(q>>8), byte(q))
		case p < 134744064:
			q := p - 526336
			return append(b, byte(0x30|(q>>24)&7), byte(q>>16), byte(q>>8), byte(q))
		default:
			return binary.BigEndian.AppendUint32(append(b, 0x38), uint32(p))
		}
	case ext:
		return ctrl(b, x.typ, x.size)
	}
	panic("unsupported test value")
}

func appendUint(b []byte, typ int, x uint64) []byte {
	var v []byte
	for x > 0 {
		v = append([]byte{byte(x)}, v...)
		x >>= 8
	}
	return append(ctrl(b, typ, len(v)), v...)
}

type trie struct {
	child [2]*trie
	data  int // offset in the data section, -1 for none
}

// db describes a test database.
type db struct {
	recordSize int
	ipVersion  int
	networks   []netip.Prefix
	records    []any  // one per network
	prefix     []byte // raw bytes put at the start of the data section
	pointers   []int  // when set, the data offset of each network instead of its record
	meta       map[string]any
}

func (c db) build() []byte {
	var data []byte
	data = append(data, c.prefix...)
	offsets := make([]int, len(c.networks))
	for i := range c.networks {
		if c.pointers != nil {
			offsets[i] = c.pointers[i]
			continue
		}
		offsets[i] = len(data)
		data = encode(data, c.records[i])
	}

	root := &trie{data: -1}
	for i, p := range c.networks {
		bits := p.Bits()
		var ip []byte
		if c.ipVersion == 6 {
			a := p.Addr().As16()
			ip = a[:]
			if p.Addr().Is4() {
				// IPv4 networks live under ::/96 in an IPv6 tree.
				v4 := p.Addr().As4()
				ip = append(make([]byte, 12), v4[:]...)
				bits += 96
			}
		} else {
			a := p.Addr().As4()
			ip = a[:]
		}
		n := root
		for j := 0; j < bits; j++ {
			bit := (ip[j>>3] >> (7 - uint(j&7))) & 1
			if n.child[bit] == nil {
				n.child[bit] = &trie{data: -1}
			}
			n = n.child[bit]
		}
		n.data = offsets[i]
	}

	// Number the inner nodes breadth first.
	var nodes []*trie
	ids := map[*trie]int{}
	queue := []*trie{root}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if n.data >= 0 {
			continue
		}
		ids[n] = len(nodes)
		nodes = append(nodes, n)
		for _, ch := range n.child {
			if ch != nil {
				queue = append(queue, ch)
			}
		}
	}
	count := len(nodes)
	rec := func(ch *trie) uint32 {
		switch {
		case ch == nil:
			return uint32(count)
		case ch.data >= 0:
			return uint32(count + 16 + ch.data)
		}
		return uint32(ids[ch])
	}
	var tree []byte
	for _, n := range nodes {
		l, r := rec(n.child[0]), rec(n.child[1])
		switch c.recordSize {
		case 24:
			tree = append(tree, byte(l>>16), byte(l>>8), byte(l), byte(r>>16), byte(r>>8), byte(r))
		case 28:
			tree = append(tree, byte(l>>16), byte(l>>8), byte(l),
				byte((l>>24)&0x0f)<<4|byte((r>>24)&0x0f), byte(r>>16), byte(r>>8), byte(r))
		case 32:
			tree = binary.BigEndian.AppendUint32(tree, l)
			tree = binary.BigEndian.AppendUint32(tree, r)
		}
	}

	meta := map[string]any{
		"node_count":                  u32(count),
		"record_size":                 u16(c.recordSize),
		"ip_version":                  u16(c.ipVersion),
		"database_type":               "Test-City",
		"languages":                   []any{"en", "uk"},
		"description":                 map[string]any{"en": "Test database"},
		"binary_format_major_version": u16(2),
		"binary_format_minor_version": u16(0),
		"build_epoch":                 uint64(1767225600),
	}
	for k, v := range c.meta {
		if v == nil {
			delete(meta, k)
		} else {
			meta[k] = v
		}
	}
	out := append(tree, make([]byte, 16)...)
	out = append(out, data...)
	out = append(out, metadataStart...)
	return encode(out, meta)
}
