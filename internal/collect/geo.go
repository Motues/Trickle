package collect

import (
	"fmt"
	"net/netip"

	"github.com/oschwald/maxminddb-golang/v2"
)

// Geo resolves country/region/city from an optional MaxMind-format database
// (DB-IP Lite or GeoLite2). A nil *Geo is valid and returns empty values.
type Geo struct {
	db *maxminddb.Reader
}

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

// OpenGeo opens a MaxMind database. DB-IP Lite City is a drop-in alternative
// to GeoLite2.
func OpenGeo(path string) (*Geo, error) {
	if path == "" {
		return nil, nil
	}
	db, err := maxminddb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("collect: open geoip database %q: %w", path, err)
	}
	return &Geo{db: db}, nil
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
