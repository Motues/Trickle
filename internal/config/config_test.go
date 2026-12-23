package config

import (
	"testing"
	"time"

	"github.com/Motues/trickle/internal/auth"
)

func TestLoadSessionTTL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{name: "default", raw: "", want: auth.DefaultTTL},
		{name: "custom", raw: "48h", want: 48 * time.Hour},
		{name: "maximum", raw: "2160h", want: auth.MaxTTL},
		{name: "zero", raw: "0s", wantErr: true},
		{name: "negative", raw: "-1h", wantErr: true},
		{name: "above maximum", raw: "2161h", wantErr: true},
		{name: "not a duration", raw: "forever", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TRICKLE_SESSION_TTL", tt.raw)
			cfg, err := Load()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load with TRICKLE_SESSION_TTL=%q succeeded, want an error", tt.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.SessionTTL != tt.want {
				t.Fatalf("SessionTTL = %s, want %s", cfg.SessionTTL, tt.want)
			}
		})
	}
}
