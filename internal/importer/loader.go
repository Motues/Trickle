package importer

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type sourceWebsite struct {
	ID       string
	Name     string
	Domain   string
	Timezone string
}

type dataset struct {
	Format      string
	Websites    []sourceWebsite
	Sessions    []map[string]any
	Events      []map[string]any
	EventData   map[string]map[string]any
	SessionData map[string]map[string]any
}

func loadDataset(path, formatHint string) (*dataset, error) {
	hint := strings.ToLower(strings.TrimSpace(formatHint))
	if hint == "" {
		hint = "auto"
	}
	switch hint {
	case "auto", "umami", "plausible":
	default:
		return nil, fmt.Errorf("import-format must be auto, umami or plausible, got %q", formatHint)
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("open import file: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("import path %q is a directory", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open import file: %w", err)
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(path))
	first := make([]byte, 512)
	n, _ := file.Read(first)
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind import file: %w", err)
	}
	trimmed := bytes.TrimSpace(first[:n])
	looksJSON := len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')

	kind := "csv"
	switch {
	case ext == ".jsonl" || ext == ".ndjson":
		kind = "jsonl"
	case ext == ".csv" || ext == ".tsv":
		kind = "csv"
	case looksJSON:
		kind = "json"
	case hint == "umami":
		kind = "json"
	}

	var ds *dataset
	switch kind {
	case "jsonl":
		ds, err = loadJSONL(file)
	case "csv":
		ds, err = loadCSV(file, ext == ".tsv")
	default:
		ds, err = loadJSON(file)
		if err != nil && (ext == ".json" || hint == "umami") {
			// A .json file containing one JSON object per line is still valid
			// JSONL; retry line by line before reporting a parse failure.
			if _, seekErr := file.Seek(0, io.SeekStart); seekErr == nil {
				if jsonl, jsonlErr := loadJSONL(file); jsonlErr == nil {
					ds, err = jsonl, nil
					kind = "jsonl"
				}
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("parse import file: %w", err)
	}
	format := kind
	if hint != "auto" {
		format = hint + "-" + kind
	} else if kind == "json" && (len(ds.Websites) > 0 || len(ds.Sessions) > 0) {
		format = "umami-json"
	} else if kind == "json" {
		format = "json"
	}
	ds.Format = format
	return ds, nil
}

func decodeJSONValue(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("multiple JSON values")
		}
		return nil, err
	}
	return value, nil
}

func asObjectList(value any) ([]map[string]any, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, obj)
	}
	return out, true
}

func getCollection(obj map[string]any, names ...string) ([]map[string]any, bool) {
	normalized := make(map[string]any, len(obj))
	for k, v := range obj {
		normalized[normKey(k)] = v
	}
	for _, name := range names {
		if value, ok := normalized[normKey(name)]; ok {
			if items, ok := asObjectList(value); ok {
				return items, true
			}
		}
	}
	return nil, false
}

func parseSourceWebsites(rows []map[string]any) []sourceWebsite {
	out := make([]sourceWebsite, 0, len(rows))
	for _, row := range rows {
		rec := normalizeRecord(row)
		site := sourceWebsite{
			ID:       recordString(rec, "id", "websiteid", "siteid"),
			Name:     recordString(rec, "name", "websitename", "sitename"),
			Domain:   recordString(rec, "domain", "sitedomain", "hostname"),
			Timezone: recordString(rec, "timezone", "tz"),
		}
		if site.ID == "" && site.Domain == "" && site.Name == "" {
			continue
		}
		out = append(out, site)
	}
	return out
}

func buildEventData(rows []map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any)
	for _, row := range rows {
		rec := normalizeRecord(row)
		eventID := recordString(rec, "eventid", "dataid", "websiteeventid", "id")
		if eventID == "" {
			continue
		}
		key := recordString(rec, "datakey", "key", "name")
		if key == "" {
			continue
		}
		value, _ := lookup(rec, "datavalue", "value")
		if out[eventID] == nil {
			out[eventID] = make(map[string]any)
		}
		out[eventID][key] = value
	}
	return out
}

func buildSessionData(rows []map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any)
	for _, row := range rows {
		rec := normalizeRecord(row)
		sessionID := recordString(rec, "sessionid", "id")
		if sessionID == "" {
			continue
		}
		key := recordString(rec, "datakey", "key", "name")
		if key == "" {
			continue
		}
		value, _ := lookup(rec, "datavalue", "value")
		if out[sessionID] == nil {
			out[sessionID] = make(map[string]any)
		}
		out[sessionID][key] = value
	}
	return out
}

func loadJSON(file *os.File) (*dataset, error) {
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	value, err := decodeJSONValue(data)
	if err != nil {
		return nil, err
	}
	ds := &dataset{
		EventData:   map[string]map[string]any{},
		SessionData: map[string]map[string]any{},
	}
	switch top := value.(type) {
	case map[string]any:
		websites, hasWebsites := getCollection(top, "websites", "sites")
		sessions, hasSessions := getCollection(top, "sessions")
		events, hasEvents := getCollection(top, "events")
		eventData, hasEventData := getCollection(top, "event_data", "eventdata")
		sessionData, hasSessionData := getCollection(top, "session_data", "sessiondata")
		if !hasWebsites && !hasSessions && !hasEvents && !hasEventData && !hasSessionData {
			// A single event object, for example one JSON line saved as .json.
			ds.Events = []map[string]any{top}
			return ds, nil
		}
		ds.Websites = parseSourceWebsites(websites)
		ds.Sessions = sessions
		ds.Events = events
		if hasEventData {
			ds.EventData = buildEventData(eventData)
		}
		if hasSessionData {
			ds.SessionData = buildSessionData(sessionData)
		}
		return ds, nil
	case []any:
		events, ok := asObjectList(top)
		if !ok {
			return nil, errors.New("top-level JSON array contains non-object items")
		}
		// A top-level array may be a list of Umami websites or events; events
		// are the most useful interpretation, matching JSONL exports.
		ds.Events = events
		return ds, nil
	default:
		return nil, errors.New("unsupported JSON top-level value")
	}
}

func loadJSONL(file *os.File) (*dataset, error) {
	ds := &dataset{
		EventData:   map[string]map[string]any{},
		SessionData: map[string]map[string]any{},
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		value, err := decodeJSONValue(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNumber, err)
		}
		obj, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("line %d: expected a JSON object", lineNumber)
		}
		ds.Events = append(ds.Events, obj)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return ds, nil
}

func loadCSV(file *os.File, tabSeparated bool) (*dataset, error) {
	reader := csv.NewReader(file)
	if tabSeparated {
		reader.Comma = '\t'
	}
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read CSV header: %w", err)
	}
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}
	ds := &dataset{
		EventData:   map[string]map[string]any{},
		SessionData: map[string]map[string]any{},
	}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read CSV row: %w", err)
		}
		obj := make(map[string]any, len(header))
		for i, column := range header {
			if i >= len(row) {
				break
			}
			value := strings.TrimSpace(row[i])
			if value == "" {
				continue
			}
			obj[column] = value
		}
		ds.Events = append(ds.Events, obj)
	}
	return ds, nil
}
