[![deps.dev](https://img.shields.io/badge/deps.dev-insights-4c8dbc)](https://deps.dev/go/github.com%2Fgoloop%2Fmmdb) [![Go Reference](https://pkg.go.dev/badge/github.com/goloop/mmdb.svg)](https://pkg.go.dev/github.com/goloop/mmdb) [![License](https://img.shields.io/badge/license-MIT-brightgreen?style=flat)](https://github.com/goloop/mmdb/blob/v1/LICENSE) [![Stay with Ukraine](https://img.shields.io/static/v1?label=Stay%20with&message=Ukraine%20♥&color=ffD700&labelColor=0057B8&style=flat)](https://u24.gov.ua/)

# mmdb

`mmdb` reads IP geolocation databases in the MMDB format (`.mmdb`) and answers
the question a service asks most: which country does this address come from.
It also reads any field of a record by path, such as the name of a city.

The package has **zero dependencies**: standard library only.

## Features

- **Country in one call** - `Country(addr)` returns the ISO 3166-1 alpha-2 code,
  `""` when the address is unknown, and an error for a damaged database or a
  country field that is not a two-letter code.
- **Any field by path** - `LookupString(addr, "city", "names", "en")`,
  `LookupStringMap` for names by language, `Lookup` for whole records.
- **Memory-mapped** - pages load on demand and are shared between processes
  that open the same file; a plain read is used where mapping is unavailable.
- **Hardened decoder** - bounds-checked tree and data, cycle detection, UTF-8
  checks, limits on depth, values and bytes per lookup; a damaged file gives
  errors, never crashes or loops, as long as an open file is not modified.
- **All layouts** - IPv4 and IPv6 databases, 24, 28 and 32-bit records,
  IPv4-mapped addresses.
- **Concurrent** - one `Reader` serves the whole process; `Close` waits for
  lookups in progress.

## Installation

```shell
go get github.com/goloop/mmdb
```

Requires Go 1.24 or newer.

## Quick start

```go
db, err := mmdb.Open("/var/lib/geoip/City.mmdb")
if err != nil {
	log.Fatal(err)
}
defer db.Close()

code, err := db.Country(netip.MustParseAddr("81.2.69.160"))
switch {
case err != nil:
	// damaged database: fail open or closed, your call
case code == "":
	// unknown origin
default:
	fmt.Println(code) // "GB"
}
```

## Reading other fields

```go
city, found, err := db.LookupString(addr, "city", "names", "en")
names, found, err := db.LookupStringMap(addr, "city", "names") // map[en:London uk:Лондон ...]
reg, found, err := db.LookupString(addr, "registered_country", "iso_code")
record, found, err := db.Lookup(addr) // map[string]any
```

`found` is false when there is no record or a key is missing; an error means
a damaged database or a value of another type.

## Updating the database

Write the new file next to the old one, rename it over the old path, open it
and swap readers. Never truncate or rewrite a file that is open: it is mapped
into memory.

## Scope

`mmdb` reads databases. Finding the client address behind proxies, allow and
block lists and the answer for an unknown country stay with the application.
It does not write databases.

## Documentation

- English reference: [DOC.md](DOC.md)
- Ukrainian reference: [DOC.UK.md](DOC.UK.md)

## License

MIT - see [LICENSE](LICENSE).

## Release v1.0.1

Faster lookups: the search tree is walked without recording the path.
