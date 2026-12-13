package collect

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedGeoLookup(t *testing.T) {
	geo, err := OpenEmbeddedGeo()
	if err != nil {
		t.Fatalf("open embedded geoip: %v", err)
	}
	defer func() {
		if err := geo.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	}()

	if !geo.Embedded() {
		t.Error("embedded database is not marked as embedded")
	}

	cases := []struct{ ip, country string }{
		{"8.8.8.8", "US"},
		{"114.114.114.114", "CN"},
		{"2606:4700:4700::1111", "CA"},
		{"::1", ""},
		{"127.0.0.1", ""},
		{"not-an-ip", ""},
	}
	for _, tc := range cases {
		country, region, city := geo.Lookup(tc.ip)
		if country != tc.country {
			t.Errorf("Lookup(%q) country = %q, want %q", tc.ip, country, tc.country)
		}
		// The compiled-in database is country-level only.
		if region != "" || city != "" {
			t.Errorf("Lookup(%q) = (%q, %q, %q), want empty region/city", tc.ip, country, region, city)
		}
	}
}

func TestEmbeddedGeoCorruptDatabase(t *testing.T) {
	original := embeddedCountryDB
	embeddedCountryDB = []byte("not a gzip stream")
	defer func() { embeddedCountryDB = original }()

	if _, err := OpenEmbeddedGeo(); err == nil {
		t.Fatal("expected an error for a corrupt embedded database")
	}
}

func TestNilGeoLookup(t *testing.T) {
	var geo *Geo
	country, region, city := geo.Lookup("8.8.8.8")
	if country != "" || region != "" || city != "" {
		t.Errorf("nil Geo returned (%q, %q, %q), want empty values", country, region, city)
	}
	if err := geo.Close(); err != nil {
		t.Errorf("nil Geo close: %v", err)
	}
	if geo.Embedded() {
		t.Error("nil Geo reports embedded")
	}
}

func TestOpenGeoEmptyPath(t *testing.T) {
	geo, err := OpenGeo("")
	if err != nil || geo != nil {
		t.Fatalf("OpenGeo(\"\") = (%v, %v), want (nil, nil)", geo, err)
	}
}

func TestGeoSourceAndHasCity(t *testing.T) {
	var nilGeo *Geo
	if got := nilGeo.Source(); got != "none" {
		t.Errorf("nil Source = %q, want none", got)
	}
	if nilGeo.HasCity() {
		t.Error("nil Geo reports city support")
	}

	embedded, err := OpenEmbeddedGeo()
	if err != nil {
		t.Fatalf("open embedded: %v", err)
	}
	t.Cleanup(func() { _ = embedded.Close() })
	if got := embedded.Source(); got != "embedded" {
		t.Errorf("embedded Source = %q", got)
	}
	if embedded.HasCity() {
		t.Error("embedded country database reports city support")
	}

	// The embedded copy is country-level. Writing it to a file must not make it
	// look city-capable: the database type decides, so a mounted country
	// database does not cause the collector to skip the online provider.
	zr, err := gzip.NewReader(bytes.NewReader(embeddedCountryDB))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read embedded database: %v", err)
	}
	if err := zr.Close(); err != nil {
		t.Fatalf("close gzip reader: %v", err)
	}
	path := filepath.Join(t.TempDir(), "geo.mmdb")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write database: %v", err)
	}
	file, err := OpenGeo(path)
	if err != nil {
		t.Fatalf("open file database: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if got := file.Source(); got != "file" {
		t.Errorf("file Source = %q", got)
	}
	if file.HasCity() {
		t.Error("country-level file database reports city support")
	}
}
