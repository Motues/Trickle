package collect

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// fakeLocator is a minimal local database with distinctive answers, so a hot
// swap can be observed without real database files.
type fakeLocator struct {
	mu                    sync.Mutex
	country, region, city string
	source                string
	hasCity               bool
	closed                bool
}

func newFakeLocator(source, country string) *fakeLocator {
	return &fakeLocator{source: source, country: country}
}

func (f *fakeLocator) Lookup(string) (string, string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.country, f.region, f.city
}

func (f *fakeLocator) Source() string { return f.source }

func (f *fakeLocator) HasCity() bool { return f.hasCity }

func (f *fakeLocator) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeLocator) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

// detailLocator also describes its file, which is how *Geo reports itself.
type detailLocator struct {
	*fakeLocator
	path        string
	databaseTyp string
	buildTime   int64
}

func (d *detailLocator) Path() string         { return d.path }
func (d *detailLocator) DatabaseType() string { return d.databaseTyp }
func (d *detailLocator) BuildTime() int64     { return d.buildTime }

func TestGeoResolverSetLocalHotSwaps(t *testing.T) {
	old := &detailLocator{
		fakeLocator: newFakeLocator(GeoSourceEmbedded, "US"),
		path:        "",
		databaseTyp: "DBIP-Country-Lite",
		buildTime:   1700000000,
	}
	fresh := &detailLocator{
		fakeLocator: newFakeLocator(GeoSourceManaged, "CN"),
		path:        filepath.Join(t.TempDir(), "dbip-city-lite.mmdb"),
		databaseTyp: "DBIP-City-Lite",
		buildTime:   1764547200,
	}
	fresh.hasCity = true

	resolver := NewGeoResolver(nil, GeoProviderLocal, "", quietGeoLogger())
	// NewGeoResolver only accepts *Geo, so the first install goes through the
	// same entry point the managed library uses.
	resolver.SetLocal(old)

	if country, _, _ := resolver.Lookup("8.8.8.8"); country != "US" {
		t.Fatalf("country before swap = %q", country)
	}
	if status := resolver.LocalStatus(); status.Source != GeoSourceEmbedded || status.CityAvailable {
		t.Fatalf("status before swap = %+v", status)
	}

	resolver.SetLocal(fresh)

	if country, region, city := resolver.Lookup("8.8.8.8"); country != "CN" || region != "" || city != "" {
		t.Errorf("lookup after swap = (%q, %q, %q)", country, region, city)
	}
	status := resolver.LocalStatus()
	if status.Source != GeoSourceManaged {
		t.Errorf("source = %q", status.Source)
	}
	if !status.CityAvailable {
		t.Error("city support was not reported")
	}
	if status.Path != fresh.path || status.DatabaseType != "DBIP-City-Lite" || status.BuildTime != 1764547200 {
		t.Errorf("details = %+v", status)
	}
	if overall := resolver.Status(); overall.LocalSource != GeoSourceManaged || !overall.LocalCityAvailable {
		t.Errorf("GeoStatus = %+v", overall)
	}
	if !old.isClosed() {
		t.Error("the replaced database was not closed")
	}

	// Removing the local database entirely still answers, with no data.
	resolver.SetLocal(nil)
	if country, _, _ := resolver.Lookup("8.8.8.8"); country != "" {
		t.Errorf("country after clearing = %q", country)
	}
	if status := resolver.LocalStatus(); status.Source != GeoSourceNone {
		t.Errorf("source after clearing = %q", status.Source)
	}
	if !fresh.isClosed() {
		t.Error("the cleared database was not closed")
	}
}

func TestGeoResolverLooksUpWhileSwapping(t *testing.T) {
	resolver := NewGeoResolver(nil, GeoProviderLocal, "", quietGeoLogger())
	first := newFakeLocator(GeoSourceEmbedded, "US")
	second := newFakeLocator(GeoSourceManaged, "CN")
	resolver.SetLocal(first)

	var wg sync.WaitGroup
	stop := make(chan struct{})

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				country, _, _ := resolver.Lookup("8.8.8.8")
				if country != "US" && country != "CN" {
					t.Errorf("unexpected country %q during a swap", country)
					return
				}
				_ = resolver.LocalStatus()
			}
		}()
	}

	for i := 0; i < 50; i++ {
		if i%2 == 0 {
			resolver.SetLocal(second)
		} else {
			resolver.SetLocal(newFakeLocator(GeoSourceManaged, "CN"))
		}
	}
	close(stop)
	wg.Wait()
}

func TestGeoResolverLocalStatusOfRealDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "geoip.mmdb")
	if err := os.WriteFile(path, embeddedRaw(t), 0o644); err != nil {
		t.Fatalf("write database: %v", err)
	}

	fileGeo, err := OpenGeo(path)
	if err != nil {
		t.Fatalf("OpenGeo: %v", err)
	}
	if got := fileGeo.Source(); got != GeoSourceFile {
		t.Errorf("Source = %q", got)
	}

	resolver := NewGeoResolver(fileGeo, GeoProviderLocal, "", quietGeoLogger())
	// Closing the mounted database releases its mapping, which the temporary
	// directory cleanup needs (Windows refuses to delete a mapped file).
	t.Cleanup(func() { resolver.SetLocal(nil) })
	status := resolver.LocalStatus()
	if status.Source != GeoSourceFile || status.Path != path {
		t.Fatalf("status = %+v", status)
	}
	if status.DatabaseType != "DBIP-Country-Lite" || status.BuildTime <= 0 {
		t.Errorf("database details = %+v", status)
	}

	managed, err := OpenManagedGeo(path)
	if err != nil {
		t.Fatalf("OpenManagedGeo: %v", err)
	}
	resolver.SetLocal(managed)
	status = resolver.LocalStatus()
	if status.Source != GeoSourceManaged {
		t.Errorf("managed source = %q", status.Source)
	}
	if country, _, _ := resolver.Lookup("8.8.8.8"); country != "US" {
		t.Errorf("lookup after mounting the managed database = %q", country)
	}
	if status.CityAvailable {
		t.Error("a country-level database reported city support")
	}
}

func TestGeoResolverLocalStatusNilReceiver(t *testing.T) {
	var resolver *GeoResolver
	resolver.SetLocal(nil)
	if got := resolver.LocalStatus(); got.Source != GeoSourceNone {
		t.Errorf("nil LocalStatus = %+v", got)
	}
	if got := resolver.Status(); got.LocalSource != GeoSourceNone || got.Provider != GeoProviderLocal {
		t.Errorf("nil Status = %+v", got)
	}
	if country, region, city := resolver.Lookup("8.8.8.8"); country != "" || region != "" || city != "" {
		t.Errorf("nil Lookup = (%q, %q, %q)", country, region, city)
	}
}

func TestGeoManagedSourceDoesNotAffectHasCity(t *testing.T) {
	// A managed but country-level database must still not claim city support:
	// the collector would otherwise skip the online provider.
	path := filepath.Join(t.TempDir(), "city.mmdb")
	if err := os.WriteFile(path, embeddedRaw(t), 0o644); err != nil {
		t.Fatalf("write database: %v", err)
	}
	geo, err := OpenManagedGeo(path)
	if err != nil {
		t.Fatalf("OpenManagedGeo: %v", err)
	}
	defer func() { _ = geo.Close() }()

	if geo.HasCity() {
		t.Error("country-level managed database reports city support")
	}
	if geo.Path() != path {
		t.Errorf("Path = %q", geo.Path())
	}
	if geo.Embedded() {
		t.Error("managed database reports embedded")
	}
	if _, err := OpenManagedGeo(filepath.Join(t.TempDir(), "missing.mmdb")); err == nil {
		t.Error("opening a missing database did not fail")
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing database error = %v", err)
	}
}
