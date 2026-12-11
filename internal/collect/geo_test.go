package collect

import "testing"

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
