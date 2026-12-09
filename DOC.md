# mmdb - reference

`mmdb` reads IP geolocation databases in the MMDB format. Full English
reference; Ukrainian in [DOC.UK.md](DOC.UK.md).

## Contents

- [Model](#model)
- [Opening](#opening)
- [Country](#country)
- [Lookups by path](#lookups-by-path)
- [Value types](#value-types)
- [Metadata](#metadata)
- [Errors](#errors)
- [Limits](#limits)
- [Updating a database](#updating-a-database)
- [Scope](#scope)

## Model

An MMDB file holds a binary search tree over the bits of an IP address, a data
section with the records the tree points to, and a metadata section. A lookup
walks the tree bit by bit to a record and decodes the part of it that was asked
for. Records are maps: a city database keeps the country under
`country.iso_code` and city names under `city.names.<language>`.

Format version 2 is supported: IPv4 and IPv6 trees and 24, 28 and 32-bit
records. In an IPv6 database IPv4 addresses are looked up under `::/96`, and an
IPv4-mapped address (`::ffff:a.b.c.d`) is treated as the IPv4 address it
carries. An IPv6 address in an IPv4 database has no record. Zones are ignored.

## Opening

```go
func Open(path string) (*Reader, error)
func FromBytes(data []byte) (*Reader, error)
func (r *Reader) Close() error
```

`Open` maps the file into memory read-only on Linux, macOS and the BSDs and
reads it whole elsewhere. With mapping, pages load on demand and processes
that open the same file share them, so twenty services on one host do not hold
twenty copies. `FromBytes` copies `data`. Both check the metadata and the
layout of the file before returning; a damaged record is reported by the
lookup that reaches it.

A `Reader` is safe for concurrent use. `Close` waits for lookups in progress,
releases the file, and makes later lookups fail with `ErrClosed`; closing
again does nothing. `Metadata` stays available after `Close`.

## Country

```go
func (r *Reader) Country(addr netip.Addr) (string, error)
```

`Country` reads `country.iso_code`. It returns:

- the two-letter code, such as `"UA"`;
- `""` and a nil error when there is no record for the address or the record
  has no country (private and reserved addresses usually have none);
- an error when the database is damaged or the field is not a two-letter
  upper-case code.

The registered country, where the network is registered, is not used as a
fallback, because it answers a different question. Read it with
`LookupString(addr, "registered_country", "iso_code")` when needed.

## Lookups by path

```go
func (r *Reader) LookupString(addr netip.Addr, path ...string) (string, bool, error)
func (r *Reader) LookupStringMap(addr netip.Addr, path ...string) (map[string]string, bool, error)
func (r *Reader) Lookup(addr netip.Addr, path ...string) (any, bool, error)
```

Each element of `path` is one map key: `("city", "names", "en")`. The second
result, `found`, is false when there is no record or a key on the path is
missing. An error means a damaged database (`ErrInvalidDatabase`), a value of
another type than requested or a path that passes through a value that is not
a map (`ErrType`), a record over the limits (`ErrLimit`) or an invalid address
(`ErrArgument`).

`LookupStringMap` requires a map whose values are all strings. `Lookup`
decodes the value at the path, or the whole record with an empty path. Values
returned belong to the caller.

A lookup by path validates each key it examines and stops at the first match.
Decoding an entire map checks every key and rejects duplicates with
`ErrInvalidDatabase`. A cycle on the search-tree path also returns that error.

## Value types

| MMDB type | Go type |
|---|---|
| map | `map[string]any` |
| array | `[]any` |
| UTF-8 string | `string` |
| bytes | `[]byte` |
| double | `float64` |
| float | `float32` |
| uint16, uint32, uint64 | `uint64` |
| int32 | `int64` |
| uint128 | `*big.Int` |
| boolean | `bool` |

## Metadata

```go
func (r *Reader) Metadata() Metadata

type Metadata struct {
	DatabaseType string
	Description  map[string]string
	Languages    []string
	BuildTime    time.Time
	NodeCount    uint32
	RecordSize   uint16
	IPVersion    uint16
	FormatMajor  uint16
	FormatMinor  uint16
}
```

`BuildTime` is in UTC. The returned slices and maps are copies.

## Errors

| Error | Meaning |
|---|---|
| `ErrInvalidDatabase` | not a well-formed database, or a record that does not decode |
| `ErrUnsupported` | a format version or record size this package does not read |
| `ErrArgument` | an invalid address, or a path that is not a regular file |
| `ErrType` | a value of another type than requested |
| `ErrLimit` | a record over the decoding limits |
| `ErrClosed` | a lookup on a closed `Reader` |

Errors from the file system are returned as they are.

## Limits

- A file may be at most `MaxFileSize` (1 GiB).
- One lookup decodes at most 32 levels of nesting, counting the path, 65536
  values and 16 MiB of strings, bytes and compared keys. Many pointers to one
  large value hit a limit instead of allocating.
- A value that contains itself on the path being read is `ErrInvalidDatabase`;
  a self-reference in a field the lookup skips does not matter.
- Strings and keys must be valid UTF-8. Metadata must hold every required
  field with its declared type and no duplicate keys.
- On Linux, macOS and the BSDs a failure to map the file is an error; the file
  is never read whole there.

## Updating a database

A mapped file must not change while it is open: truncating it can crash the
process on the next lookup. Write the new file next to the old one, rename it
over the old path (an atomic replace on the same file system), open it, swap
readers, then close the old one. `Close` waits for lookups still running on it.

## Scope

`mmdb` reads databases. It does not write them, download them, choose the
client address behind proxies, keep allow or block lists, or decide what an
unknown country means.
