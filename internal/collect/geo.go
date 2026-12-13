package collect

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"io"
	"net/netip"
	"strings"

	"github.com/oschwald/maxminddb-golang/v2"
)

// embeddedCountryDB is the gzipped DB-IP Lite country database compiled into
// every binary. Shipping it means a fresh install already has country data for
// the dashboard map instead of silently recording an empty country for every
// visitor until the operator mounts a GeoIP file.
//
// The database is CC BY 4.0; see NOTICE.md. Refresh it with
// `node scripts/fetch-geoip.mjs`.
//
//go:embed data/dbip-country-lite.mmdb.gz
var embeddedCountryDB []byte

// Geo resolves country/region/city from a MaxMind-format database (DB-IP Lite
// or GeoLite2). A nil *Geo is valid and returns empty values.
type Geo struct {
	db *maxminddb.Reader
	// embedded is true for the compiled-in database. It is informational only.
	embedded bool
	// managed is true for a database Trickle downloaded or uploaded itself. It
	// only changes the reported source, not how lookups work.
	managed bool
	// path is the database file, empty for the compiled-in copy.
	path string
}

// Database sources reported by Source() and the settings API.
const (
	GeoSourceEmbedded = "embedded"
	GeoSourceFile     = "file"
	GeoSourceManaged  = "managed"
	GeoSourceNone     = "none"
)

type geoRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Subdivisions []struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"subdivisions"`
}

// OpenGeo opens a MaxMind database from disk. DB-IP Lite City is a drop-in
// alternative to GeoLite2. An empty path disables geolocation (nil, nil).
func OpenGeo(path string) (*Geo, error) {
	if path == "" {
		return nil, nil
	}
	db, err := maxminddb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("collect: open geoip database %q: %w", path, err)
	}
	return &Geo{db: db, path: path}, nil
}

// OpenManagedGeo opens a database Trickle downloaded or uploaded itself. It is
// the same file-backed database as OpenGeo, but lookups are reported as source
// "managed" so the settings page can tell its own copy from a configured one.
func OpenManagedGeo(path string) (*Geo, error) {
	geo, err := OpenGeo(path)
	if err != nil || geo == nil {
		return geo, err
	}
	geo.managed = true
	return geo, nil
}

// OpenEmbeddedGeo opens the country database compiled into the binary. Country
// lookups work; region and city are empty because the embedded database is
// country-level only. Use OpenGeo with a city-level file to get all three.
func OpenEmbeddedGeo() (*Geo, error) {
	zr, err := gzip.NewReader(bytes.NewReader(embeddedCountryDB))
	if err != nil {
		return nil, fmt.Errorf("collect: open embedded geoip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	data, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("collect: unpack embedded geoip: %w", err)
	}
	db, err := maxminddb.OpenBytes(data)
	if err != nil {
		return nil, fmt.Errorf("collect: read embedded geoip: %w", err)
	}
	return &Geo{db: db, embedded: true}, nil
}

// Embedded reports whether this Geo uses the compiled-in database.
func (g *Geo) Embedded() bool { return g != nil && g.embedded }

// Source describes where the database came from: "embedded", "file" or "none".
// It is safe to call on a nil Geo and is surfaced in the settings UI.
func (g *Geo) Source() string {
	if g == nil || g.db == nil {
		return GeoSourceNone
	}
	switch {
	case g.embedded:
		return GeoSourceEmbedded
	case g.managed:
		return GeoSourceManaged
	}
	return GeoSourceFile
}

// Path returns the database file. It is empty for the compiled-in copy.
func (g *Geo) Path() string {
	if g == nil {
		return ""
	}
	return g.path
}

// DatabaseType is the MaxMind database type, e.g. "DBIP-City-Lite". It is empty
// when no database is loaded.
func (g *Geo) DatabaseType() string {
	if g == nil || g.db == nil {
		return ""
	}
	return g.db.Metadata.DatabaseType
}

// BuildTime is the database build timestamp in Unix seconds, 0 when unknown.
func (g *Geo) BuildTime() int64 {
	if g == nil || g.db == nil {
		return 0
	}
	return int64(g.db.Metadata.BuildEpoch)
}

// HasCity reports whether region and city lookups can be expected to return
// data. The compiled-in database is country-level only. For a mounted file the
// database type decides: a country database is not city-capable even though it
// is a file. Unknown types fall back to probing a well-known public address,
// because an empty result may simply mean an address is not covered.
func (g *Geo) HasCity() bool {
	if g == nil || g.db == nil || g.embedded {
		return false
	}
	databaseType := strings.ToLower(g.db.Metadata.DatabaseType)
	switch {
	case strings.Contains(databaseType, "city"):
		return true
	case strings.Contains(databaseType, "country"):
		return false
	}

	var rec geoRecord
	addr := netip.MustParseAddr("8.8.8.8")
	if result := g.db.Lookup(addr); result.Found() && result.Decode(&rec) == nil {
		return len(rec.Subdivisions) > 0 || len(rec.City.Names) > 0
	}
	return true
}

// Close releases the database.
func (g *Geo) Close() error {
	if g == nil || g.db == nil {
		return nil
	}
	return g.db.Close()
}

// Lookup returns empty strings when the address is unknown or the database is
// absent. It never fails the collection path.
func (g *Geo) Lookup(ip string) (country, region, city string) {
	if g == nil || g.db == nil {
		return "", "", ""
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", "", ""
	}

	result := g.db.Lookup(addr.Unmap())
	if !result.Found() {
		return "", "", ""
	}

	var rec geoRecord
	if err := result.Decode(&rec); err != nil {
		return "", "", ""
	}

	if len(rec.Subdivisions) > 0 {
		region = rec.Subdivisions[0].Names["en"]
	}
	return rec.Country.ISOCode, region, rec.City.Names["en"]
}
