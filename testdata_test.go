package mmdb

import (
	"bytes"
	"net/netip"
	"os"
	"testing"
)

// exampleDB is the database the examples open: testdata/city.mmdb.
func exampleDB() []byte {
	return db{
		recordSize: 28,
		ipVersion:  6,
		networks: []netip.Prefix{
			netip.MustParsePrefix("81.2.69.160/27"),
			netip.MustParsePrefix("2a02:2378::/32"),
		},
		records: []any{london, map[string]any{
			"city":    map[string]any{"names": map[string]any{"en": "Kyiv", "uk": "Київ"}},
			"country": map[string]any{"iso_code": "UA"},
		}},
	}.build()
}

// TestTestdata keeps testdata/city.mmdb in step with exampleDB. Run with
// MMDB_UPDATE=1 to rewrite it.
func TestTestdata(t *testing.T) {
	want := exampleDB()
	if os.Getenv("MMDB_UPDATE") == "1" {
		if err := os.WriteFile("testdata/city.mmdb", want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile("testdata/city.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("testdata/city.mmdb is stale; run with MMDB_UPDATE=1")
	}
}
