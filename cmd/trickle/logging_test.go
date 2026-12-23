package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/Motues/trickle/internal/config"
)

func TestNewLoggerToText(t *testing.T) {
	var buf bytes.Buffer
	logger := newLoggerTo(&buf, config.Config{LogLevel: slog.LevelInfo, LogFormat: config.LogFormatText})
	logger.Info("listening", "addr", ":3000")

	out := buf.String()
	if !strings.Contains(out, "msg=listening") || !strings.Contains(out, "addr=:3000") {
		t.Fatalf("text log = %q", out)
	}
	if strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("text format emitted JSON: %q", out)
	}
}

func TestNewLoggerToJSON(t *testing.T) {
	var buf bytes.Buffer
	logger := newLoggerTo(&buf, config.Config{LogLevel: slog.LevelInfo, LogFormat: config.LogFormatJSON})
	logger.Info("listening", "addr", ":3000", "request_id", "req-1")

	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("json log is not valid JSON: %v (%s)", err, buf.String())
	}
	if record["msg"] != "listening" || record["addr"] != ":3000" || record["request_id"] != "req-1" {
		t.Fatalf("json log = %+v", record)
	}
}

func TestNewLoggerToRespectsLevel(t *testing.T) {
	var buf bytes.Buffer
	logger := newLoggerTo(&buf, config.Config{LogLevel: slog.LevelWarn, LogFormat: config.LogFormatJSON})
	logger.Info("quiet")
	logger.Warn("loud")
	out := buf.String()
	if strings.Contains(out, "quiet") {
		t.Errorf("info log emitted at warn level: %s", out)
	}
	if !strings.Contains(out, "loud") {
		t.Errorf("warn log missing: %s", out)
	}
}
