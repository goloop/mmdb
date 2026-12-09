package mmdb

import (
	"fmt"
	"net/netip"
)

// Country returns the ISO 3166-1 alpha-2 code of the country of addr, read
// from the country.iso_code field of its record. It returns "" with a nil
// error when the database has no record for addr or the record has no
// country, and an error when the database is damaged or the field is not a
// two-letter code.
//
// The registered country (where the network is registered, which may
// differ) is not used as a fallback; read it with LookupString when needed.
func (r *Reader) Country(addr netip.Addr) (string, error) {
	s, ok, err := r.LookupString(addr, "country", "iso_code")
	if err != nil || !ok {
		return "", err
	}
	if len(s) != 2 || s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' {
		return "", fmt.Errorf("%w: expected a two-letter country code", ErrType)
	}
	return s, nil
}

// LookupString returns the string at path in the record of addr: each path
// element is a map key, such as ("city", "names", "en"). found is false
// when there is no record or a key is missing; an error means a damaged
// database, a value of another type, or an invalid address.
func (r *Reader) LookupString(addr netip.Addr, path ...string) (s string, found bool, err error) {
	err = r.at(addr, path, func(d decoder, off int) error {
		var err error
		s, _, err = d.str(off)
		found = err == nil
		return err
	})
	return s, found, err
}

// LookupStringMap returns the map of strings at path in the record of addr,
// such as the names of a city by language: ("city", "names"). The map
// belongs to the caller. found and the error are as for LookupString; a map
// holding a value that is not a string is ErrType.
func (r *Reader) LookupStringMap(addr netip.Addr, path ...string) (m map[string]string, found bool, err error) {
	err = r.at(addr, path, func(d decoder, off int) error {
		var err error
		m, err = d.stringMap(off, len(path))
		found = err == nil
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return m, found, nil
}

// Lookup decodes the value at path in the record of addr, or the whole
// record with an empty path. Values decode to
//
//	map         map[string]any
//	array       []any
//	string      string
//	bytes       []byte
//	double      float64
//	float       float32
//	uint16, uint32, uint64  uint64
//	int32       int64
//	uint128     *big.Int
//	boolean     bool
//
// found and the error are as for LookupString.
func (r *Reader) Lookup(addr netip.Addr, path ...string) (v any, found bool, err error) {
	err = r.at(addr, path, func(d decoder, off int) error {
		var err error
		v, _, err = d.value(off, len(path))
		found = err == nil
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return v, found, nil
}

// at finds the record of addr, follows path and calls fn with the offset of
// the value found. fn is not called when nothing is found.
func (r *Reader) at(addr netip.Addr, path []string, fn func(decoder, int) error) error {
	if r == nil || r.db == nil {
		return ErrClosed
	}
	db := r.db
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed {
		return ErrClosed
	}
	off, ok, err := db.find(addr)
	if err != nil || !ok {
		return err
	}
	d := decoder{buf: db.data, budget: newBudget()}
	off, ok, err = d.find(off, path)
	if err == nil && ok {
		err = fn(d, off)
	}
	return wrap(err)
}

// wrap turns internal decoding errors into ErrInvalidDatabase.
func wrap(err error) error {
	switch err {
	case nil, ErrType, ErrLimit:
		return err
	}
	return fmt.Errorf("%w: %v", ErrInvalidDatabase, err)
}
