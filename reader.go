package mmdb

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"
)

var (
	// ErrInvalidDatabase reports a file that is not a well-formed database:
	// a missing or broken metadata section, a search tree or data section
	// that does not fit, or a record that does not decode.
	ErrInvalidDatabase = errors.New("mmdb: invalid database")

	// ErrUnsupported reports a well-formed database of a format version or
	// record size this package does not read.
	ErrUnsupported = errors.New("mmdb: unsupported database")

	// ErrArgument reports an invalid address, or a path that is not a
	// regular file.
	ErrArgument = errors.New("mmdb: invalid argument")

	// ErrType reports a value of another type than the lookup asked for.
	ErrType = errors.New("mmdb: unexpected value type")

	// ErrLimit reports a record that exceeds the decoding limits: nesting
	// depth, number of values or bytes produced.
	ErrLimit = errors.New("mmdb: decoding limit exceeded")

	// ErrClosed reports a lookup on a closed Reader.
	ErrClosed = errors.New("mmdb: reader is closed")
)

// MaxFileSize is the largest database Open and FromBytes accept.
const MaxFileSize = 1 << 30

// metadataStart marks the beginning of the metadata section.
var metadataStart = []byte("\xab\xcd\xefMaxMind.com")

// metadataWindow is how far from the end of the file the marker is sought.
const metadataWindow = 128 << 10

// Metadata describes a database.
type Metadata struct {
	DatabaseType string            // such as "City" or "Country" editions
	Description  map[string]string // by language code
	Languages    []string          // languages of the names in the records
	BuildTime    time.Time         // UTC
	NodeCount    uint32
	RecordSize   uint16 // bits per search tree record: 24, 28 or 32
	IPVersion    uint16 // 4 or 6
	FormatMajor  uint16
	FormatMinor  uint16
}

// Reader looks addresses up in a database. It is safe for concurrent use.
// Copies of a Reader share one database and one closed state.
type Reader struct {
	db *database
}

// database is the state every copy of a Reader shares.
type database struct {
	mu       sync.RWMutex
	closed   bool
	release  func() error
	meta     Metadata
	tree     []byte // the search tree
	data     []byte // the data section
	nodeSize int
	ipv4     uint32 // node where IPv4 lookups start in an IPv6 tree
	ipv4Path nodePath
}

// Open opens the database at path. On Linux, macOS and the BSDs the file is
// mapped into memory read-only, so its pages are loaded on demand and shared
// between processes that open the same file; elsewhere it is read whole.
//
// A mapped file must not change while it is open. Replace a database by
// writing the new file elsewhere and renaming it over the old path, then
// open it again; never truncate or rewrite the open file in place.
func Open(path string) (*Reader, error) {
	// Check the type before opening: opening a FIFO would block.
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrArgument, path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err = f.Stat(); err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrArgument, path)
	}
	size := st.Size()
	if size <= 0 || size > MaxFileSize {
		return nil, fmt.Errorf("%w: size %d", ErrInvalidDatabase, size)
	}
	buf, release, err := loadFile(f, int(size))
	if err != nil {
		return nil, err
	}
	r, err := newReader(buf, release)
	if err != nil && release != nil {
		release()
	}
	return r, err
}

// readFile reads an already size-checked regular file on systems without
// mapping. The extra byte detects growth without a second large allocation.
func readFile(r io.Reader, size int) ([]byte, error) {
	buf := make([]byte, size+1)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	if n != size {
		return nil, fmt.Errorf("%w: file size changed while reading", ErrInvalidDatabase)
	}
	return buf[:size], nil
}

// FromBytes reads a database held in memory. It copies data, so the caller
// may reuse the slice.
func FromBytes(data []byte) (*Reader, error) {
	if len(data) == 0 || len(data) > MaxFileSize {
		return nil, fmt.Errorf("%w: size %d", ErrInvalidDatabase, len(data))
	}
	r, err := newReader(data, nil)
	if err != nil {
		return nil, err
	}
	r.db.tree = bytes.Clone(r.db.tree)
	r.db.data = bytes.Clone(r.db.data)
	return r, nil
}

// Close releases the database. It waits for lookups in progress; later
// lookups through this Reader or any copy of it fail with ErrClosed.
// Closing again does nothing.
func (r *Reader) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	db := r.db
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return nil
	}
	db.closed = true
	db.tree, db.data = nil, nil
	if db.release != nil {
		return db.release()
	}
	return nil
}

// Metadata returns the description of the database. It stays available
// after Close.
func (r *Reader) Metadata() Metadata {
	if r == nil || r.db == nil {
		return Metadata{}
	}
	m := r.db.meta
	m.Languages = append([]string(nil), m.Languages...)
	if m.Description != nil {
		d := make(map[string]string, len(m.Description))
		for k, v := range m.Description {
			d[k] = v
		}
		m.Description = d
	}
	return m
}

func newReader(buf []byte, release func() error) (*Reader, error) {
	start := max(len(buf)-metadataWindow, 0)
	i := bytes.LastIndex(buf[start:], metadataStart)
	if i < 0 {
		return nil, fmt.Errorf("%w: no metadata section", ErrInvalidDatabase)
	}
	metaAt := start + i
	meta, err := readMetadata(buf[metaAt+len(metadataStart):])
	if err != nil {
		return nil, err
	}
	if meta.FormatMajor != 2 {
		return nil, fmt.Errorf("%w: format version %d", ErrUnsupported, meta.FormatMajor)
	}
	var nodeSize int
	switch meta.RecordSize {
	case 24:
		nodeSize = 6
	case 28:
		nodeSize = 7
	case 32:
		nodeSize = 8
	default:
		return nil, fmt.Errorf("%w: record size %d", ErrUnsupported, meta.RecordSize)
	}
	if meta.IPVersion != 4 && meta.IPVersion != 6 {
		return nil, fmt.Errorf("%w: IP version %d", ErrInvalidDatabase, meta.IPVersion)
	}
	if meta.NodeCount == 0 {
		return nil, fmt.Errorf("%w: empty search tree", ErrInvalidDatabase)
	}
	treeSize := int64(meta.NodeCount) * int64(nodeSize)
	if treeSize+16 > int64(metaAt) {
		return nil, fmt.Errorf("%w: search tree does not fit", ErrInvalidDatabase)
	}
	for _, b := range buf[treeSize : treeSize+16] {
		if b != 0 {
			return nil, fmt.Errorf("%w: missing data section separator", ErrInvalidDatabase)
		}
	}
	db := &database{
		release:  release,
		meta:     meta,
		tree:     buf[:treeSize],
		data:     buf[treeSize+16 : metaAt],
		nodeSize: nodeSize,
	}
	if meta.IPVersion == 6 {
		var prefix [12]byte
		db.ipv4, err = db.walk(0, prefix[:], &db.ipv4Path)
		if err != nil {
			return nil, err
		}
	}
	return &Reader{db: db}, nil
}

// record returns the left (bit 0) or right (bit 1) record of a node.
func (db *database) record(node uint32, bit byte) uint32 {
	off := int(node) * db.nodeSize
	b := db.tree[off : off+db.nodeSize]
	switch db.nodeSize {
	case 6:
		if bit == 0 {
			return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
		}
		return uint32(b[3])<<16 | uint32(b[4])<<8 | uint32(b[5])
	case 7:
		if bit == 0 {
			return uint32(b[3]&0xf0)<<20 | uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
		}
		return uint32(b[3]&0x0f)<<24 | uint32(b[4])<<16 | uint32(b[5])<<8 | uint32(b[6])
	default:
		if bit == 0 {
			return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
		}
		return uint32(b[4])<<24 | uint32(b[5])<<16 | uint32(b[6])<<8 | uint32(b[7])
	}
}

// nodePath holds the ancestors of one address. Nodes may be shared between
// networks, but a node cannot be its own ancestor.
type nodePath struct {
	nodes   [128]uint32
	count   int
	highest uint32
}

func (db *database) walk(node uint32, ip []byte, path *nodePath) (uint32, error) {
	for i := 0; i < len(ip)*8 && node < db.meta.NodeCount; i++ {
		// New node numbers usually increase. Only search on a backward edge
		// or while still below the highest previously visited node.
		if node <= path.highest && slices.Contains(path.nodes[:path.count], node) {
			return 0, fmt.Errorf("%w: cycle in search tree", ErrInvalidDatabase)
		}
		path.nodes[path.count] = node
		path.count++
		path.highest = max(path.highest, node)
		bit := (ip[i>>3] >> (7 - uint(i&7))) & 1
		node = db.record(node, bit)
	}
	return node, nil
}

// descend follows the bits of ip from node without remembering the way.
// high is the highest node visited so far, node included. It reports
// ordered false when a node number did not exceed every earlier one. Only
// then can a node be its own ancestor, and the caller repeats the walk
// with walk, which keeps the path and tells a shared node from a cycle.
func (db *database) descend(node, high uint32, ip []byte) (leaf uint32, ordered bool) {
	n := db.meta.NodeCount
	tree := db.tree
	bits := len(ip) * 8
	ordered = true
	switch db.nodeSize {
	case 6:
		for i := 0; i < bits && node < n; i++ {
			off := int(node)*6 + int(ip[i>>3]>>(7-uint(i&7))&1)*3
			b := tree[off : off+3 : off+3]
			node = uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
			if node > high {
				high = node
			} else {
				ordered = false
			}
		}
	case 7:
		for i := 0; i < bits && node < n; i++ {
			off := int(node) * 7
			b := tree[off : off+7 : off+7]
			if ip[i>>3]>>(7-uint(i&7))&1 == 0 {
				node = uint32(b[3]&0xf0)<<20 | uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2])
			} else {
				node = uint32(b[3]&0x0f)<<24 | uint32(b[4])<<16 | uint32(b[5])<<8 | uint32(b[6])
			}
			if node > high {
				high = node
			} else {
				ordered = false
			}
		}
	default:
		for i := 0; i < bits && node < n; i++ {
			off := int(node)*8 + int(ip[i>>3]>>(7-uint(i&7))&1)*4
			b := tree[off : off+4 : off+4]
			node = uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
			if node > high {
				high = node
			} else {
				ordered = false
			}
		}
	}
	return node, ordered
}

// find walks the search tree for addr and returns the offset of its record
// in the data section, or found false when the database has none.
func (db *database) find(addr netip.Addr) (offset int, found bool, err error) {
	if !addr.IsValid() {
		return 0, false, fmt.Errorf("%w: invalid address", ErrArgument)
	}
	addr = addr.WithZone("").Unmap()
	var ip []byte
	var a4 [4]byte
	var a16 [16]byte
	// ordered is false when the IPv4 subtree starts at a node numbered
	// below one of its ancestors.
	start, ordered := uint32(0), true
	switch {
	case addr.Is4():
		a4 = addr.As4()
		ip = a4[:]
		if db.meta.IPVersion == 6 {
			start = db.ipv4
			ordered = db.ipv4Path.count == 0 || start > db.ipv4Path.highest
		}
	case db.meta.IPVersion == 4:
		return 0, false, nil // an IPv6 address in an IPv4 database
	default:
		a16 = addr.As16()
		ip = a16[:]
	}
	n := db.meta.NodeCount
	node := start
	if ordered {
		node, ordered = db.descend(start, start, ip)
	}
	if !ordered {
		var path nodePath
		if start != 0 || addr.Is4() && db.meta.IPVersion == 6 {
			path = db.ipv4Path
		}
		if node, err = db.walk(start, ip, &path); err != nil {
			return 0, false, err
		}
	}
	switch {
	case node == n:
		return 0, false, nil
	case node < n:
		return 0, false, fmt.Errorf("%w: search tree deeper than the address", ErrInvalidDatabase)
	}
	off := int64(node) - int64(n) - 16
	if off < 0 || off >= int64(len(db.data)) {
		return 0, false, fmt.Errorf("%w: record pointer out of range", ErrInvalidDatabase)
	}
	return int(off), true, nil
}

// readMetadata reads the metadata map strictly: required fields with their
// declared types, no duplicate keys, and optional fields that are well
// formed when present.
func readMetadata(section []byte) (Metadata, error) {
	var meta Metadata
	bad := func(what string) error {
		return fmt.Errorf("%w: metadata: %s", ErrInvalidDatabase, what)
	}
	d := &decoder{buf: section, budget: newBudget()}
	typ, size, payload, _, err := d.resolve(0)
	if err != nil || typ != typeMap {
		return meta, bad("not a map")
	}
	seen := map[string]bool{}
	unsigned := func(off, want int, field string) (uint64, error) {
		t, s, p, _, err := d.resolve(off)
		if err != nil || t != want {
			return 0, bad("field " + field)
		}
		v, err := d.scalar(t, s, p)
		if err != nil {
			return 0, bad("field " + field)
		}
		return v.(uint64), nil
	}
	p := payload
	for i := 0; i < size; i++ {
		key, next, err := d.str(p)
		if err != nil {
			return meta, bad("key")
		}
		if seen[key] {
			return meta, bad("duplicate key " + key)
		}
		seen[key] = true
		var x uint64
		switch key {
		case "node_count":
			x, err = unsigned(next, typeUint32, key)
			meta.NodeCount = uint32(x)
		case "record_size":
			x, err = unsigned(next, typeUint16, key)
			meta.RecordSize = uint16(x)
		case "ip_version":
			x, err = unsigned(next, typeUint16, key)
			meta.IPVersion = uint16(x)
		case "binary_format_major_version":
			x, err = unsigned(next, typeUint16, key)
			meta.FormatMajor = uint16(x)
		case "binary_format_minor_version":
			x, err = unsigned(next, typeUint16, key)
			meta.FormatMinor = uint16(x)
		case "build_epoch":
			x, err = unsigned(next, typeUint64, key)
			if err == nil && x > 1<<62 {
				err = bad("field build_epoch")
			}
			meta.BuildTime = time.Unix(int64(x), 0).UTC()
		case "database_type":
			meta.DatabaseType, _, err = d.str(next)
			if err != nil {
				err = bad("field database_type")
			}
		case "languages":
			meta.Languages, err = stringArray(d, next)
			if err != nil {
				err = bad("field languages")
			}
		case "description":
			meta.Description, err = d.stringMap(next, 1)
			if err != nil {
				err = bad("field description")
			}
		}
		if err != nil {
			return meta, err
		}
		if p, err = d.skip(next, 1); err != nil {
			return meta, bad("value of " + key)
		}
	}
	for _, field := range []string{"node_count", "record_size", "ip_version", "database_type",
		"binary_format_major_version", "binary_format_minor_version", "build_epoch"} {
		if !seen[field] {
			return meta, bad("missing field " + field)
		}
	}
	return meta, nil
}

// stringArray decodes an array of strings.
func stringArray(d *decoder, off int) ([]string, error) {
	typ, size, payload, _, err := d.resolve(off)
	if err != nil || typ != typeArray {
		return nil, errType
	}
	out := make([]string, 0, min(size, 64))
	p := payload
	for i := 0; i < size; i++ {
		s, next, err := d.str(p)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
		p = next
	}
	return out, nil
}
