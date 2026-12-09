package mmdb_test

import (
	"fmt"
	"net/netip"

	"github.com/goloop/mmdb"
)

func Example() {
	db, err := mmdb.Open("testdata/city.mmdb")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer db.Close()

	for _, s := range []string{"81.2.69.160", "2a02:2378::1", "10.0.0.1"} {
		code, err := db.Country(netip.MustParseAddr(s))
		switch {
		case err != nil:
			fmt.Println(s, "error:", err) // decide whether to fail open or closed
		case code == "":
			fmt.Println(s, "unknown")
		default:
			fmt.Println(s, code)
		}
	}
	// Output:
	// 81.2.69.160 GB
	// 2a02:2378::1 UA
	// 10.0.0.1 unknown
}

func ExampleReader_LookupString() {
	db, err := mmdb.Open("testdata/city.mmdb")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer db.Close()

	addr := netip.MustParseAddr("2a02:2378::1")
	city, found, err := db.LookupString(addr, "city", "names", "en")
	fmt.Println(city, found, err)

	names, _, _ := db.LookupStringMap(addr, "city", "names")
	fmt.Println(names["uk"])
	// Output:
	// Kyiv true <nil>
	// Київ
}

func ExampleReader_Metadata() {
	db, err := mmdb.Open("testdata/city.mmdb")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer db.Close()

	m := db.Metadata()
	fmt.Println(m.DatabaseType, m.IPVersion, m.RecordSize, m.BuildTime.Year())
	// Output: Test-City 6 28 2026
}
