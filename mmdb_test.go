package mmdb

import (
	"bytes"
	"errors"
	"math/big"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

var (
	ukraine = map[string]any{"country": map[string]any{"iso_code": "UA"}}
	london  = map[string]any{
		"city":               map[string]any{"names": map[string]any{"en": "London", "uk": "Лондон"}},
		"country":            map[string]any{"iso_code": "GB"},
		"registered_country": map[string]any{"iso_code": "US"},
	}
	usa = map[string]any{"country": map[string]any{"iso_code": "US"}}
)

func sample(recordSize, ipVersion int) db {
	c := db{
		recordSize: recordSize,
		ipVersion:  ipVersion,
		networks:   []netip.Prefix{netip.MustParsePrefix("1.2.3.0/24"), netip.MustParsePrefix("81.2.69.160/27")},
		records:    []any{ukraine, london},
	}
	if ipVersion == 6 {
		c.networks = append(c.networks, netip.MustParsePrefix("2001:4860::/32"))
		c.records = append(c.records, usa)
	}
	return c
}

func open(t testing.TB, b []byte) *Reader {
	t.Helper()
	r, err := FromBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestCountryMatrix(t *testing.T) {
	for _, size := range []int{24, 28, 32} {
		for _, v := range []int{4, 6} {
			r := open(t, sample(size, v).build())
			cases := map[string]string{
				"1.2.3.0":        "UA",
				"1.2.3.255":      "UA",
				"1.2.2.255":      "",
				"1.2.4.0":        "",
				"81.2.69.160":    "GB",
				"81.2.69.191":    "GB",
				"81.2.69.159":    "",
				"81.2.69.192":    "",
				"::ffff:1.2.3.4": "UA",
				"8.8.8.8":        "",
				"2001:4860::1":   "",
			}
			if v == 6 {
				cases["2001:4860::1"] = "US"
				cases["2001:4860:ffff:ffff:ffff:ffff:ffff:ffff"] = "US"
				cases["2001:4861::"] = ""
				cases["::1.2.3.4"] = "UA" // the IPv4 subtree is the first 96 zero bits
			}
			for a, want := range cases {
				got, err := r.Country(addr(a))
				if err != nil || got != want {
					t.Errorf("record %d, IPv%d: Country(%s) = %q, %v; want %q", size, v, a, got, err, want)
				}
			}
		}
	}
}

func TestMetadata(t *testing.T) {
	r := open(t, sample(28, 6).build())
	m := r.Metadata()
	if m.DatabaseType != "Test-City" || m.RecordSize != 28 || m.IPVersion != 6 ||
		m.FormatMajor != 2 || m.NodeCount == 0 ||
		!m.BuildTime.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) || m.BuildTime.Location() != time.UTC ||
		!reflect.DeepEqual(m.Languages, []string{"en", "uk"}) || m.Description["en"] != "Test database" {
		t.Fatalf("Metadata = %+v", m)
	}
	m.Languages[0] = "xx"
	m.Description["en"] = "changed"
	if r.Metadata().Languages[0] != "en" || r.Metadata().Description["en"] != "Test database" {
		t.Fatal("Metadata shares state with the caller")
	}
}

func TestLookups(t *testing.T) {
	r := open(t, sample(24, 6).build())
	ip := addr("81.2.69.170")

	s, ok, err := r.LookupString(ip, "city", "names", "uk")
	if err != nil || !ok || s != "Лондон" {
		t.Fatalf("LookupString = %q, %v, %v", s, ok, err)
	}
	s, ok, err = r.LookupString(ip, "registered_country", "iso_code")
	if err != nil || !ok || s != "US" {
		t.Fatalf("registered = %q, %v, %v", s, ok, err)
	}
	if _, ok, err := r.LookupString(ip, "city", "names", "de"); ok || err != nil {
		t.Fatalf("missing key = %v, %v", ok, err)
	}
	if _, ok, err := r.LookupString(addr("9.9.9.9"), "country"); ok || err != nil {
		t.Fatalf("missing record = %v, %v", ok, err)
	}
	if _, _, err := r.LookupString(ip, "city"); !errors.Is(err, ErrType) {
		t.Fatalf("map as string = %v", err)
	}
	if _, _, err := r.LookupString(ip, "city", "names", "en", "deeper"); !errors.Is(err, ErrType) {
		t.Fatalf("path through a string = %v", err)
	}

	names, ok, err := r.LookupStringMap(ip, "city", "names")
	if err != nil || !ok || !reflect.DeepEqual(names, map[string]string{"en": "London", "uk": "Лондон"}) {
		t.Fatalf("LookupStringMap = %v, %v, %v", names, ok, err)
	}
	if _, _, err := r.LookupStringMap(ip, "city"); !errors.Is(err, ErrType) {
		t.Fatalf("map of maps = %v", err)
	}
	if m, ok, err := r.LookupStringMap(ip, "nothing"); m != nil || ok || err != nil {
		t.Fatalf("missing map = %v, %v, %v", m, ok, err)
	}

	whole, ok, err := r.Lookup(ip)
	if err != nil || !ok || !reflect.DeepEqual(whole, london) {
		t.Fatalf("Lookup = %v, %v, %v", whole, ok, err)
	}
	if _, _, err := r.Lookup(netip.Addr{}); !errors.Is(err, ErrArgument) {
		t.Fatalf("zero address = %v", err)
	}
	if got, err := r.Country(addr("::ffff:1.2.3.4%eth0")); err != nil || got != "UA" {
		t.Fatalf("zone = %q, %v", got, err)
	}
}

func TestTypes(t *testing.T) {
	big128, _ := new(big.Int).SetString("1329227995784915872903807060280344576", 10) // 2^120
	rec := map[string]any{
		"str": "text", "bytes": raw{1, 2, 3}, "double": 1.5, "float": f32(2.5),
		"u16": u16(65535), "u32": u32(1 << 31), "u64": uint64(1 << 63), "zero": u16(0),
		"i32": i32(-7), "u128": big128, "yes": true, "no": false,
		"array": []any{"a", u16(1), []any{}}, "empty": map[string]any{},
		"long": string(make([]byte, 70000)),
	}
	r := open(t, db{recordSize: 24, ipVersion: 4,
		networks: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, records: []any{rec}}.build())
	v, ok, err := r.Lookup(addr("10.1.2.3"))
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := map[string]any{
		"str": "text", "bytes": []byte{1, 2, 3}, "double": 1.5, "float": float32(2.5),
		"u16": uint64(65535), "u32": uint64(1 << 31), "u64": uint64(1 << 63), "zero": uint64(0),
		"i32": int64(-7), "u128": big128, "yes": true, "no": false,
		"array": []any{"a", uint64(1), []any{}}, "empty": map[string]any{},
		"long": string(make([]byte, 70000)),
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("Lookup = %#v", v)
	}
	if _, err := r.Country(addr("10.0.0.1")); err != nil {
		t.Fatalf("no country = %v", err)
	}
}

func TestPointers(t *testing.T) {
	// The data section starts with shared values; records point at them.
	var shared []byte
	nameAt := len(shared)
	shared = encode(shared, "iso_code")
	countryAt := len(shared)
	shared = encode(shared, ordered{{ptr(nameAt), "PL"}})
	recordAt := len(shared)
	shared = encode(shared, ordered{{"country", ptr(countryAt)}, {"other", ptr(countryAt)}})

	c := db{recordSize: 24, ipVersion: 4, prefix: shared,
		networks: []netip.Prefix{netip.MustParsePrefix("5.5.0.0/16"), netip.MustParsePrefix("6.6.0.0/16")},
		pointers: []int{recordAt, countryAt}}
	r := open(t, c.build())
	if got, err := r.Country(addr("5.5.5.5")); err != nil || got != "PL" {
		t.Fatalf("Country via pointers = %q, %v", got, err)
	}
	v, _, err := r.Lookup(addr("5.5.5.5"))
	want := map[string]any{"country": map[string]any{"iso_code": "PL"}, "other": map[string]any{"iso_code": "PL"}}
	if err != nil || !reflect.DeepEqual(v, want) {
		t.Fatalf("Lookup = %v, %v", v, err)
	}
	if s, ok, err := r.LookupString(addr("6.6.6.6"), "iso_code"); err != nil || !ok || s != "PL" {
		t.Fatalf("record is a map reached directly = %q, %v, %v", s, ok, err)
	}
}

// broken returns a database whose only record is the raw data given.
func broken(data []byte) []byte {
	return db{recordSize: 24, ipVersion: 4, prefix: data,
		networks: []netip.Prefix{netip.MustParsePrefix("7.0.0.0/8")}, pointers: []int{0}}.build()
}

func TestBrokenRecords(t *testing.T) {
	selfMap := encode(nil, ordered{{"country", ptr(0)}}) // a map that contains itself
	deep := []byte{}
	for i := 0; i < maxDepth+2; i++ {
		deep = encode(deep, ext{typeMap, 1})
		deep = encode(deep, "country")
	}
	deep = encode(deep, "UA")
	wide := encode(nil, ext{typeArray, 1 << 20})
	for i := 0; i < 1<<17; i++ {
		wide = encode(wide, false)
	}

	cases := map[string]struct {
		data []byte
		want error
	}{
		"pointer to pointer": {append(encode(nil, ptr(2)), encode(nil, ptr(0))...), ErrInvalidDatabase},
		"cycle":              {selfMap, ErrInvalidDatabase},
		"deep":               {deep, ErrLimit},
		"wide":               {wide, ErrLimit},
		"out of bounds":      {encode(nil, ext{typeString, 100}), ErrInvalidDatabase},
		"pointer past end":   {encode(nil, ptr(5000)), ErrInvalidDatabase},
		"bad double":         {append(encode(nil, ext{typeDouble, 4}), 0, 0, 0, 0), ErrInvalidDatabase},
		"bad uint16":         {append(encode(nil, ext{typeUint16, 3}), 0, 0, 0), ErrInvalidDatabase},
		"bad bool":           {encode(nil, ext{typeBool, 2}), ErrInvalidDatabase},
		"end marker":         {encode(nil, ext{typeEnd, 0}), ErrInvalidDatabase},
		"container":          {encode(nil, ext{typeContainer, 0}), ErrInvalidDatabase},
		"bad extended":       {[]byte{0x00, 0x00}, ErrInvalidDatabase},
		"key not a string":   {encode(nil, ordered{{u16(1), "x"}}), ErrInvalidDatabase},
	}
	for name, c := range cases {
		r, err := FromBytes(broken(c.data))
		if err != nil {
			t.Fatalf("%s: FromBytes = %v", name, err)
		}
		if _, _, err := r.Lookup(addr("7.7.7.7")); !errors.Is(err, c.want) {
			t.Errorf("%s: Lookup = %v, want %v", name, err, c.want)
		}
	}
	// A path lookup never expands what it skips.
	r := open(t, broken(encode(nil, ordered{{"skip", ptr(0)}, {"country", ordered{{"iso_code", "UA"}}}})))
	if got, err := r.Country(addr("7.7.7.7")); err != nil || got != "UA" {
		t.Fatalf("Country past a self pointer = %q, %v", got, err)
	}
	r = open(t, broken(encode(nil, map[string]any{"country": map[string]any{"iso_code": "ukr"}})))
	if _, err := r.Country(addr("7.7.7.7")); !errors.Is(err, ErrType) {
		t.Fatalf("Country of a bad code = %v", err)
	}
}

func TestBrokenFiles(t *testing.T) {
	good := sample(24, 4).build()
	cases := map[string][]byte{
		"empty":          {},
		"no metadata":    good[:len(good)-200],
		"truncated tree": append(append([]byte(nil), metadataStart...), good[len(good)-200:]...),
		"garbage":        []byte("not a database at all"),
	}
	for _, field := range []string{"node_count", "record_size", "ip_version", "database_type", "binary_format_major_version", "build_epoch"} {
		cases["no "+field] = db{recordSize: 24, ipVersion: 4, meta: map[string]any{field: nil}}.build()
	}
	cases["bad separator"] = func() []byte {
		b := sample(24, 4).build()
		r := open(t, b)
		b[len(r.db.tree)+3] = 1
		return b
	}()
	cases["metadata not a map"] = append(append([]byte{}, metadataStart...), encode(nil, "x")...)
	cases["node count too big"] = db{recordSize: 24, ipVersion: 4, meta: map[string]any{"node_count": u32(1 << 30)}}.build()
	cases["ip version"] = db{recordSize: 24, ipVersion: 4, meta: map[string]any{"ip_version": u16(5)}}.build()
	cases["zero nodes"] = db{recordSize: 24, ipVersion: 4, meta: map[string]any{"node_count": u32(0)}}.build()
	for name, b := range cases {
		if _, err := FromBytes(b); !errors.Is(err, ErrInvalidDatabase) {
			t.Errorf("%s: FromBytes = %v", name, err)
		}
	}
	for name, meta := range map[string]map[string]any{
		"record size": {"record_size": u16(20)},
		"format":      {"binary_format_major_version": u16(3)},
	} {
		if _, err := FromBytes(db{recordSize: 24, ipVersion: 4, meta: meta}.build()); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: FromBytes = %v", name, err)
		}
	}
	// A record pointer past the data section is reported by the lookup.
	r := open(t, db{recordSize: 24, ipVersion: 4,
		networks: []netip.Prefix{netip.MustParsePrefix("7.0.0.0/8")}, pointers: []int{1 << 20}}.build())
	if _, err := r.Country(addr("7.1.1.1")); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("pointer past data = %v", err)
	}
}

func TestOpenAndClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.mmdb")
	if err := os.WriteFile(path, sample(32, 6).build(), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.Country(addr("1.2.3.4")); err != nil || got != "UA" {
		t.Fatalf("Country = %q, %v", got, err)
	}

	// Lookups running while Close is called finish or see ErrClosed.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				got, err := r.Country(addr("81.2.69.170"))
				if err != nil && !errors.Is(err, ErrClosed) || err == nil && got != "GB" {
					t.Errorf("concurrent Country = %q, %v", got, err)
					return
				}
			}
		}()
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := r.Close(); err != nil {
		t.Fatal("second Close:", err)
	}
	if _, err := r.Country(addr("1.2.3.4")); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close = %v", err)
	}
	if r.Metadata().DatabaseType != "Test-City" {
		t.Fatal("Metadata lost after Close")
	}

	if _, err := Open(filepath.Join(t.TempDir(), "missing.mmdb")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file = %v", err)
	}
	if _, err := Open(t.TempDir()); err == nil {
		t.Fatal("directory opened")
	}
	empty := filepath.Join(t.TempDir(), "empty.mmdb")
	os.WriteFile(empty, nil, 0o644)
	if _, err := Open(empty); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("empty file = %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad.mmdb")
	os.WriteFile(bad, []byte("garbage"), 0o644)
	if _, err := Open(bad); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("bad file = %v", err)
	}
}

func TestFromBytesCopies(t *testing.T) {
	b := sample(24, 4).build()
	r := open(t, b)
	for i := range b {
		b[i] = 0
	}
	if got, err := r.Country(addr("1.2.3.4")); err != nil || got != "UA" {
		t.Fatalf("Country after the caller's slice changed = %q, %v", got, err)
	}
	if m := r.Metadata(); m.DatabaseType != "Test-City" || m.Description["en"] != "Test database" {
		t.Fatalf("metadata after the caller's slice changed = %+v", m)
	}
}

func TestReadFileSize(t *testing.T) {
	for _, size := range []int{2, 3, 4} {
		got, err := readFile(bytes.NewReader([]byte("abc")), size)
		if size == 3 {
			if err != nil || string(got) != "abc" {
				t.Fatalf("readFile = %q, %v", got, err)
			}
		} else if got != nil || !errors.Is(err, ErrInvalidDatabase) {
			t.Fatalf("changed size %d: readFile = %q, %v", size, got, err)
		}
	}
}

func TestTreeCycle(t *testing.T) {
	for _, version := range []int{4, 6} {
		data := db{recordSize: 24, ipVersion: version,
			networks: []netip.Prefix{netip.MustParsePrefix("128.0.0.0/1")}, records: []any{usa}}.build()
		// In the IPv4 subtree the left branch leads back to the root.
		// The right branch still has an ordinary country record.
		start := int(open(t, data).db.ipv4) * 6
		clear(data[start : start+3])
		r := open(t, data)
		if code, err := r.Country(addr("64.0.0.1")); code != "" || !errors.Is(err, ErrInvalidDatabase) {
			t.Fatalf("IPv%d cycle: Country = %q, %v", version, code, err)
		}
		if code, err := r.Country(addr("128.0.0.1")); err != nil || code != "US" {
			t.Fatalf("IPv%d right branch: Country = %q, %v", version, code, err)
		}
	}
}

func FuzzFromBytes(f *testing.F) {
	for _, size := range []int{24, 28, 32} {
		f.Add(sample(size, 6).build(), []byte{1, 2, 3, 4})
		f.Add(sample(size, 4).build(), []byte{81, 2, 69, 170})
	}
	f.Fuzz(func(t *testing.T, b []byte, ip []byte) {
		r, err := FromBytes(b)
		if err != nil {
			return
		}
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			return
		}
		_, _ = r.Country(a)
		_, _, _ = r.Lookup(a)
		_, _, _ = r.LookupStringMap(a, "city", "names")
		_ = r.Metadata()
	})
}

func FuzzMetadata(f *testing.F) {
	db := exampleDB()
	f.Add(db[bytes.LastIndex(db, metadataStart)+len(metadataStart):])
	f.Add(encode(nil, ordered{{"languages", []any{"en", "uk"}}}))
	f.Add(encode(nil, ordered{{"description", ordered{{"uk", "Київ"}}}}))
	f.Fuzz(func(t *testing.T, section []byte) {
		if len(section) > metadataWindow-len(metadataStart) {
			return
		}
		if _, err := readMetadata(section); err != nil && !errors.Is(err, ErrInvalidDatabase) {
			t.Fatalf("metadata decoding returned %v", err)
		}
	})
}

// Keep the tree and metadata valid so every input reaches the record decoder.
func FuzzRecord(f *testing.F) {
	f.Add(encode(nil, ukraine), "country")
	f.Add(encode(nil, ordered{{"key", "value"}}), "key")
	f.Add(encode(nil, ordered{{"key", ptr(0)}}), "key")
	ip := addr("7.7.7.7")
	f.Fuzz(func(t *testing.T, data []byte, key string) {
		r := open(t, broken(data))
		_, _, _ = r.Lookup(ip)
		v, found, err := r.Lookup(ip, key)
		s, stringFound, stringErr := r.LookupString(ip, key)
		_, _, _ = r.LookupStringMap(ip, key)
		if err != nil {
			return
		}
		if !found {
			if stringFound || stringErr != nil {
				t.Fatal("string lookup disagrees on a missing key")
			}
			return
		}
		if want, ok := v.(string); ok {
			if !stringFound || stringErr != nil || s != want {
				t.Fatal("string lookup disagrees with the decoded value")
			}
		} else if stringFound || !errors.Is(stringErr, ErrType) {
			t.Fatal("string lookup accepted a different type")
		}
	})
}

func BenchmarkCountry(b *testing.B) {
	r := open(b, sample(28, 6).build())
	ip := addr("81.2.69.170")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = r.Country(ip)
	}
}

func TestPathCycle(t *testing.T) {
	self := encode(nil, ordered{{"a", ptr(0)}, {"country", ordered{{"iso_code", "UA"}}}})
	r := open(t, broken(self))
	ip := addr("7.7.7.7")
	if got, err := r.Country(ip); err != nil || got != "UA" {
		t.Fatalf("Country beside an unselected cycle = %q, %v", got, err)
	}
	if _, _, err := r.LookupString(ip, "a", "country", "iso_code"); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("path through a cycle = %v", err)
	}
	if _, _, err := r.Lookup(ip, "a"); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("value containing the path = %v", err)
	}
	if _, _, err := r.Lookup(ip); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("whole record with a cycle = %v", err)
	}
}

func TestDepthAcrossPath(t *testing.T) {
	// 20 maps on the path and 20 more below: 40 levels in all.
	var b []byte
	path := make([]string, 0, 20)
	for i := 0; i < 40; i++ {
		b = encode(b, ext{typeMap, 1})
		b = encode(b, "k")
		if i < 20 {
			path = append(path, "k")
		}
	}
	b = encode(b, "leaf")
	r := open(t, broken(b))
	if _, _, err := r.Lookup(addr("7.7.7.7"), path...); !errors.Is(err, ErrLimit) {
		t.Fatalf("Lookup below a long path = %v", err)
	}
}

func TestStringLookupDepth(t *testing.T) {
	ip := addr("7.7.7.7")
	path := make([]string, maxDepth)
	var v any = "leaf"
	for i := range path {
		path[i] = "k"
		v = ordered{{"k", v}}
	}
	r := open(t, broken(encode(nil, v)))
	if _, ok, err := r.LookupString(ip, path...); ok || !errors.Is(err, ErrLimit) {
		t.Fatalf("string past maximum depth: found %v, error %v", ok, err)
	}
	if _, ok, err := r.LookupStringMap(ip, path[:maxDepth-1]...); ok || !errors.Is(err, ErrLimit) {
		t.Fatalf("string map with leaf past maximum depth: found %v, error %v", ok, err)
	}
	v = v.(ordered)[0].v
	r = open(t, broken(encode(nil, v)))
	if s, ok, err := r.LookupString(ip, path[:maxDepth-1]...); !ok || err != nil || s != "leaf" {
		t.Fatalf("string at maximum depth = %q, %v, %v", s, ok, err)
	}
}

func TestInvalidUTF8(t *testing.T) {
	r := open(t, broken(encode(nil, map[string]any{"country": map[string]any{"iso_code": "\xff\xfe"}})))
	if _, err := r.Country(addr("7.7.7.7")); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("invalid UTF-8 = %v", err)
	}
	r = open(t, broken(encode(nil, ordered{{"\xff", "x"}})))
	if _, _, err := r.Lookup(addr("7.7.7.7")); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("invalid UTF-8 key = %v", err)
	}
	for _, key := range []string{"requested", "\xff"} {
		if _, ok, err := r.LookupString(addr("7.7.7.7"), key); ok || !errors.Is(err, ErrInvalidDatabase) {
			t.Fatalf("path lookup with invalid UTF-8 key: found %v, error %v", ok, err)
		}
	}
}

func TestStringMapStopsEarly(t *testing.T) {
	// The first value is a map; the second would blow the budget if decoded.
	huge := make([]any, 0, 70000)
	for i := 0; i < 70000; i++ {
		huge = append(huge, false)
	}
	rec := encode(nil, ordered{{"names", ordered{{"a", map[string]any{}}, {"b", huge}}}})
	r := open(t, broken(rec))
	if _, _, err := r.LookupStringMap(addr("7.7.7.7"), "names"); !errors.Is(err, ErrType) {
		t.Fatalf("LookupStringMap = %v", err)
	}
	dup := encode(nil, ordered{{"names", ordered{{"a", "x"}, {"a", "y"}}}})
	r = open(t, broken(dup))
	if _, _, err := r.LookupStringMap(addr("7.7.7.7"), "names"); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("duplicate key = %v", err)
	}
	if _, ok, err := r.Lookup(addr("7.7.7.7")); ok || !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("duplicate key in whole record: found %v, error %v", ok, err)
	}
}

func TestStrictMetadata(t *testing.T) {
	cases := map[string]map[string]any{
		"node_count as uint64":    {"node_count": uint64(3)},
		"record_size as uint32":   {"record_size": u32(24)},
		"database_type as bytes":  {"database_type": raw("x")},
		"languages not strings":   {"languages": []any{"en", u16(1)}},
		"languages not array":     {"languages": "en"},
		"description not strings": {"description": map[string]any{"en": u16(1)}},
		"build_epoch as uint32":   {"build_epoch": u32(1)},
	}
	for name, meta := range cases {
		b := sample(24, 4)
		b.meta = meta
		if _, err := FromBytes(b.build()); !errors.Is(err, ErrInvalidDatabase) {
			t.Errorf("%s: FromBytes = %v", name, err)
		}
	}
	// A duplicate top-level key.
	c := sample(24, 4)
	good := c.build()
	i := len(good) - len(metadataStart)
	for ; i >= 0; i-- {
		if string(good[i:i+len(metadataStart)]) == string(metadataStart) {
			break
		}
	}
	meta := ordered{
		{"node_count", u32(open(t, good).Metadata().NodeCount)}, {"record_size", u16(24)},
		{"ip_version", u16(4)}, {"database_type", "Test"}, {"binary_format_major_version", u16(2)},
		{"binary_format_minor_version", u16(0)}, {"build_epoch", uint64(1)}, {"ip_version", u16(4)},
	}
	bad := encode(append(append([]byte{}, good[:i]...), metadataStart...), meta)
	if _, err := FromBytes(bad); !errors.Is(err, ErrInvalidDatabase) {
		t.Fatalf("duplicate metadata key = %v", err)
	}
	ok := encode(append(append([]byte{}, good[:i]...), metadataStart...), meta[:7])
	if _, err := FromBytes(ok); err != nil {
		t.Fatalf("hand-built metadata = %v", err)
	}
}

func TestCopiesShareState(t *testing.T) {
	r := open(t, sample(24, 4).build())
	cp := *r
	if err := cp.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Country(addr("1.2.3.4")); !errors.Is(err, ErrClosed) {
		t.Fatalf("original after closing a copy = %v", err)
	}
	var zero Reader
	if _, err := zero.Country(addr("1.2.3.4")); !errors.Is(err, ErrClosed) {
		t.Fatalf("zero Reader = %v", err)
	}
	if zero.Close() != nil || zero.Metadata().DatabaseType != "" {
		t.Fatal("zero Reader Close or Metadata")
	}
}

func TestCloseWaitsForLookups(t *testing.T) {
	r := open(t, sample(24, 4).build())
	r.db.mu.RLock() // a lookup in progress
	done := make(chan struct{})
	go func() {
		r.Close()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("Close returned while a lookup was running")
	case <-time.After(50 * time.Millisecond):
	}
	r.db.mu.RUnlock()
	<-done
}

func TestPointerSizes(t *testing.T) {
	d := &decoder{buf: []byte{
		0x20 | 0x05, 0x01, // ss=0: 0x501
		0x28 | 0x01, 0x02, 0x03, // ss=1: 0x10203 + 2048
		0x30 | 0x01, 0x02, 0x03, 0x04, // ss=2: 0x1020304 + 526336
		0x38, 0x01, 0x02, 0x03, 0x04, // ss=3: 0x01020304
	}}
	want := []struct{ ptr, next int }{
		{0x501, 2},
		{0x10203 + 2048, 5},
		{0x1020304 + 526336, 9},
		{0x01020304, 14},
	}
	off := 0
	for i, w := range want {
		typ, p, next, err := d.header(off)
		if err != nil || typ != typePointer || p != w.ptr || next != w.next {
			t.Fatalf("pointer %d: %d %#x %d %v", i, typ, p, next, err)
		}
		off = next
	}
	// Truncated pointers.
	for _, b := range [][]byte{{0x20}, {0x28, 1}, {0x30, 1, 2}, {0x38, 1, 2, 3}} {
		if _, _, _, err := (&decoder{buf: b}).header(0); err == nil {
			t.Fatalf("truncated %x accepted", b)
		}
	}
}

func TestFarPointers(t *testing.T) {
	// Values placed past 2048 and 526336 bytes are reached by the wider
	// pointer forms.
	for _, pad := range []int{3000, 600000} {
		prefix := make([]byte, pad)
		for i := range prefix {
			prefix[i] = 0x40 // empty string, a harmless filler
		}
		at := len(prefix)
		prefix = encode(prefix, ordered{{"iso_code", "NO"}})
		rec := len(prefix)
		prefix = encode(prefix, ordered{{"country", ptr(at)}})
		r := open(t, db{recordSize: 24, ipVersion: 4, prefix: prefix,
			networks: []netip.Prefix{netip.MustParsePrefix("7.0.0.0/8")}, pointers: []int{rec}}.build())
		if got, err := r.Country(addr("7.7.7.7")); err != nil || got != "NO" {
			t.Fatalf("pad %d: %q, %v", pad, got, err)
		}
	}
}

func TestReplaceByRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "geo.mmdb")
	if err := os.WriteFile(path, sample(24, 4).build(), 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()

	next := db{recordSize: 24, ipVersion: 4,
		networks: []netip.Prefix{netip.MustParsePrefix("1.2.3.0/24")}, records: []any{usa}}
	tmp := filepath.Join(dir, "geo.mmdb.new")
	if err := os.WriteFile(tmp, next.build(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	fresh, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()

	if got, err := old.Country(addr("1.2.3.4")); err != nil || got != "UA" {
		t.Fatalf("old reader after rename = %q, %v", got, err)
	}
	if got, err := fresh.Country(addr("1.2.3.4")); err != nil || got != "US" {
		t.Fatalf("new reader = %q, %v", got, err)
	}
}

// reference finds the record of a the slow way: it keeps the whole path
// and checks every node against it.
func reference(db *database, a netip.Addr) (uint32, error) {
	a = a.Unmap()
	var path nodePath
	node := uint32(0)
	ip := a.AsSlice()
	if a.Is4() && db.meta.IPVersion == 6 {
		node, path = db.ipv4, db.ipv4Path
	}
	return db.walk(node, ip, &path)
}

// TestWalkAgreement damages search trees at random and checks that the
// quick walk and the path-keeping walk give the same answer for every
// address: the same record, the same miss or the same refusal of a cycle.
func TestWalkAgreement(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	networks := []netip.Prefix{
		netip.MustParsePrefix("1.2.3.0/24"), netip.MustParsePrefix("81.2.69.160/27"),
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.7.0/28"),
	}
	six := []netip.Prefix{netip.MustParsePrefix("2001:4860::/32"), netip.MustParsePrefix("2a02:6b8::/29")}
	for _, size := range []int{24, 28, 32} {
		for _, version := range []int{4, 6} {
			c := db{recordSize: size, ipVersion: version, networks: networks}
			if version == 6 {
				c.networks = append(append([]netip.Prefix(nil), networks...), six...)
			}
			for range c.networks {
				c.records = append(c.records, usa)
			}
			clean := c.build()
			nodes := int(open(t, clean).db.meta.NodeCount)
			refused, shared := 0, 0
			for round := 0; round < 120; round++ {
				data := bytes.Clone(clean)
				// Point a few records at random nodes: some edges then lead
				// backwards to a shared node, some close a cycle.
				for i := 0; i < round%4; i++ {
					node, target := rng.IntN(nodes), uint32(rng.IntN(nodes))
					at := node * size / 4
					switch size {
					case 24:
						at += 3 * rng.IntN(2)
						data[at], data[at+1], data[at+2] = byte(target>>16), byte(target>>8), byte(target)
					case 28:
						data[at], data[at+1], data[at+2] = byte(target>>16), byte(target>>8), byte(target)
						data[at+3] &= 0x0f
					default:
						at += 4 * rng.IntN(2)
						data[at], data[at+1], data[at+2], data[at+3] = byte(target>>24), byte(target>>16), byte(target>>8), byte(target)
					}
				}
				r, err := FromBytes(data)
				if err != nil {
					continue // the cycle is on the way to the IPv4 subtree
				}
				for i := 0; i < 200; i++ {
					var a netip.Addr
					switch p := c.networks[rng.IntN(len(c.networks))]; {
					case i%3 == 0 && version == 6:
						var b [16]byte
						for j := range b {
							b[j] = byte(rng.UintN(256))
						}
						a = netip.AddrFrom16(b)
					case i%3 == 1:
						a = netip.AddrFrom4([4]byte{byte(rng.UintN(256)), byte(rng.UintN(256)), byte(rng.UintN(256)), byte(rng.UintN(256))})
					default:
						a = p.Addr().Next()
					}
					if a.Is6() && !a.Is4In6() && version == 4 {
						continue
					}
					want, wantErr := reference(r.db, a)
					off, found, err := r.db.find(a)
					n := r.db.meta.NodeCount
					switch {
					case wantErr != nil || want < n:
						refused++
						if !errors.Is(err, ErrInvalidDatabase) {
							t.Fatalf("size %d, IPv%d, %s: find = %d, %v, %v, want a refusal", size, version, a, off, found, err)
						}
					case want == n:
						if found || err != nil {
							t.Fatalf("size %d, IPv%d, %s: find = %d, %v, %v, want a miss", size, version, a, off, found, err)
						}
					default:
						shared++
						if wantOff := int64(want) - int64(n) - 16; wantOff >= 0 && wantOff < int64(len(r.db.data)) &&
							(!found || err != nil || int64(off) != wantOff) {
							t.Fatalf("size %d, IPv%d, %s: find = %d, %v, %v, want offset %d", size, version, a, off, found, err, wantOff)
						}
					}
				}
			}
			if refused == 0 || shared == 0 {
				t.Fatalf("size %d, IPv%d: %d refusals and %d records, the test does not reach both walks", size, version, refused, shared)
			}
		}
	}
}

func BenchmarkLookup(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 2))
	c := db{recordSize: 28, ipVersion: 6}
	seen := map[netip.Prefix]bool{}
	var four, six []netip.Addr
	records := []any{ukraine, london, usa}
	for len(c.networks) < 20000 {
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(1 + rng.IntN(222)), byte(rng.IntN(256)), byte(rng.IntN(256)), 0}), 24)
		if !seen[p] {
			seen[p] = true
			c.networks, c.records = append(c.networks, p), append(c.records, records[len(c.networks)%3])
			four = append(four, p.Addr().Next())
		}
	}
	for len(six) < 5000 {
		p := netip.PrefixFrom(netip.AddrFrom16([16]byte{0x20, 0x01, byte(rng.IntN(256)), byte(rng.IntN(256)), byte(rng.IntN(256)), byte(rng.IntN(256))}), 48)
		if !seen[p] {
			seen[p] = true
			c.networks, c.records = append(c.networks, p), append(c.records, records[len(c.networks)%3])
			six = append(six, p.Addr().Next())
		}
	}
	r := open(b, c.build())
	run := func(name string, addrs []netip.Addr, lookup func(netip.Addr)) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				lookup(addrs[i%len(addrs)])
				i++
			}
		})
	}
	run("CountryIPv4", four, func(a netip.Addr) { _, _ = r.Country(a) })
	run("CountryIPv6", six, func(a netip.Addr) { _, _ = r.Country(a) })
	run("Miss", []netip.Addr{addr("250.1.2.3")}, func(a netip.Addr) { _, _ = r.Country(a) })
	run("Record", four, func(a netip.Addr) { _, _, _ = r.Lookup(a) })
}
