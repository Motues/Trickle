package collect

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestOnlineGeoStats(t *testing.T) {
	var failing atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failing.Load() {
			http.Error(w, "upstream unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"geo":{"country_code":"US","region":"California","city":"Mountain View"}}`)
	}))
	defer srv.Close()

	before := OnlineGeoStats().IPInfo
	online := newOnlineGeo(GeoProviderIPInfo, "token", srv.URL, "", true)
	if _, err := online.fresh(context.Background(), "8.8.8.8"); err != nil {
		t.Fatalf("successful lookup: %v", err)
	}
	failing.Store(true)
	if _, err := online.fresh(context.Background(), "8.8.4.4"); err == nil {
		t.Fatal("failing lookup succeeded")
	}

	after := OnlineGeoStats().IPInfo
	if got := after.Requests - before.Requests; got != 2 {
		t.Errorf("requests delta = %d, want 2", got)
	}
	if got := after.Errors - before.Errors; got != 1 {
		t.Errorf("errors delta = %d, want 1", got)
	}
}
