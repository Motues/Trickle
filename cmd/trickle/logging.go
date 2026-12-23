package main

import (
	"io"
	"log/slog"
	"os"

	"github.com/Motues/trickle/internal/config"
)

// newLogger builds the process logger. TRICKLE_LOG_FORMAT selects the handler:
// key=value text by default, or JSON for log collectors.
func newLogger(cfg config.Config) *slog.Logger {
	return newLoggerTo(os.Stderr, cfg)
}

// newLoggerTo is newLogger with an explicit destination, for tests.
func newLoggerTo(w io.Writer, cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == config.LogFormatJSON {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}
