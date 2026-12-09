// Package mmdb reads IP geolocation databases in the MMDB format (".mmdb")
// and answers the question a service asks most: which country does this
// address come from.
//
//	db, err := mmdb.Open("/var/lib/geoip/City.mmdb")
//	if err != nil {
//		return err
//	}
//	defer db.Close()
//
//	code, err := db.Country(addr) // "UA", or "" when unknown
//
// Country reads country.iso_code. LookupString and LookupStringMap read any
// string or map of strings by path, such as the names of a city by
// language, and Lookup decodes a whole record or any part of it.
//
// # Files and memory
//
// Open maps the file into memory read-only where the platform allows it, so
// pages load on demand and processes that open the same file share them;
// elsewhere it reads the file whole. FromBytes reads a database already in
// memory. A Reader is safe for concurrent use; Close waits for lookups in
// progress. Replace a database by renaming a new file over the old path and
// opening it again, never by rewriting the open file.
//
// # Safety
//
// The search tree, the metadata and every value are bounds-checked. Decoding
// one lookup is limited in nesting depth, number of values and bytes
// produced, so a damaged or hostile file yields an error, never a crash,
// an endless loop or a large allocation.
//
// # Scope
//
// The package reads databases. Choosing the client address behind proxies,
// allow and block lists and what to answer when the country is unknown stay
// with the application.
package mmdb
