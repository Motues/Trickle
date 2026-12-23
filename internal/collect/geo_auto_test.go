package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestGeoLibraryDownloadChecksum(t *testing.T) {
	payload := embeddedGzip(t)
	sum := sha256.Sum256(payload)
	good := hex.EncodeToString(sum[:])
	host := newReleaseHost(t, payload, testMonth, "2026-11")

	t.Run("matching checksum installs", func(t *testing.T) {
		lib, _, swapper := newTestGeoLibrary(t, func(opts *GeoLibraryOptions) {
			opts.ExpectedSHA256 = good
		})
		ctx := t.Context()
		if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
			t.Fatalf("SetURLTemplate: %v", err)
		}
		if err := lib.StartDownload(testMonth, false); err != nil {
			t.Fatalf("StartDownload: %v", err)
		}
		if state := waitForDownload(t, lib); state.State != GeoStateReady {
			t.Fatalf("download state = %q (%s), want ready", state.State, state.Error)
		}
		if swapper.LocalGeoStatus().Source != GeoSourceManaged {
			t.Fatalf("mounted source = %q", swapper.LocalGeoStatus().Source)
		}
	})

	t.Run("mismatch fails and keeps the old database", func(t *testing.T) {
		dir := t.TempDir()
		settings := newFakeSettingStore()
		swapper := &recordingSwapper{}
		t.Cleanup(swapper.Close)
		base := GeoLibraryOptions{
			Dir: dir, Store: settings, Swapper: swapper, Logger: quietGeoLogger(), Now: testNow,
		}
		first := NewGeoLibrary(base)
		ctx := t.Context()
		if err := first.SetURLTemplate(ctx, host.template()); err != nil {
			t.Fatalf("SetURLTemplate: %v", err)
		}
		if err := first.StartDownload(testMonth, false); err != nil {
			t.Fatalf("first StartDownload: %v", err)
		}
		if state := waitForDownload(t, first); state.State != GeoStateReady {
			t.Fatalf("first download state = %q (%s)", state.State, state.Error)
		}
		old := installedDatabase(t, first)
		first.Wait()

		// A second library with a wrong checksum tries to replace the database.
		bad := base
		bad.ExpectedSHA256 = strings.Repeat("0", 64)
		second := NewGeoLibrary(bad)
		t.Cleanup(func() { second.Wait() })
		if err := second.StartDownload("2026-11", true); err != nil {
			t.Fatalf("second StartDownload: %v", err)
		}
		state := waitForDownload(t, second)
		if state.State != GeoStateFailed || !strings.Contains(state.Error, "checksum") {
			t.Fatalf("mismatched download state = %q (%s)", state.State, state.Error)
		}
		if now := installedDatabase(t, second); string(now) != string(old) {
			t.Fatalf("mismatched download replaced the installed database (%d -> %d bytes)", len(old), len(now))
		}
		if swapper.LocalGeoStatus().Source != GeoSourceManaged {
			t.Fatalf("mounted source after mismatch = %q", swapper.LocalGeoStatus().Source)
		}
	})
}

func TestGeoLibraryAutoUpdateMonthly(t *testing.T) {
	payload := embeddedGzip(t)
	sum := sha256.Sum256(payload)
	host := newReleaseHost(t, payload, "2026-11")
	lib, _, swapper := newTestGeoLibrary(t, func(opts *GeoLibraryOptions) {
		opts.AutoUpdate = true
		opts.UpdateInterval = time.Hour
		opts.ExpectedSHA256 = hex.EncodeToString(sum[:])
	})
	ctx := t.Context()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}
	if err := lib.AutoUpdateOnce(ctx); err != nil {
		t.Fatalf("AutoUpdateOnce: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("auto download state = %q (%s)", state.State, state.Error)
	}
	if swapper.LocalGeoStatus().Source != GeoSourceManaged {
		t.Fatalf("auto-update did not mount the database")
	}

	// A second check sees the same published month and must not download again.
	before := 0
	for _, req := range host.requests() {
		if req.method == "GET" {
			before++
		}
	}
	if err := lib.AutoUpdateOnce(ctx); err != nil {
		t.Fatalf("second AutoUpdateOnce: %v", err)
	}
	lib.Wait()
	after := 0
	for _, req := range host.requests() {
		if req.method == "GET" {
			after++
		}
	}
	if after != before {
		t.Fatalf("auto-update downloaded again for the installed month (%d -> %d GETs)", before, after)
	}

	// Canceling the loop context stops it without affecting the mounted data.
	loopCtx, cancel := context.WithCancel(context.Background())
	lib.StartAutoUpdate(loopCtx)
	cancel()
	lib.Wait()
	if swapper.LocalGeoStatus().Source != GeoSourceManaged {
		t.Fatalf("mounted source after auto-update stop = %q", swapper.LocalGeoStatus().Source)
	}
	if err := lib.AutoUpdateOnce(t.Context()); err != nil {
		t.Fatalf("AutoUpdateOnce failed after stopping the loop: %v", err)
	}
}
