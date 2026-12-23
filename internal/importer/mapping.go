package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/store"
)

func normKey(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch r {
		case '_', '-', ' ', '.', '/', ':':
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func normalizeRecord(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[normKey(k)] = v
	}
	return out
}

func lookup(rec map[string]any, aliases ...string) (any, bool) {
	for _, alias := range aliases {
		value, ok := rec[alias]
		if !ok || value == nil {
			continue
		}
		if text, isString := value.(string); isString && strings.TrimSpace(text) == "" {
			continue
		}
		return value, true
	}
	return nil, false
}

func stringVal(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case float64:
		if math.Trunc(x) == x && !math.IsInf(x, 0) && math.Abs(x) < 1e18 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return stringVal(float64(x))
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func recordString(rec map[string]any, aliases ...string) string {
	value, ok := lookup(rec, aliases...)
	if !ok {
		return ""
	}
	return stringVal(value)
}

func stableID(prefix string, parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return prefix + "_" + hex.EncodeToString(h.Sum(nil))[:30]
}

func sourceKey(parts ...string) string {
	joined := strings.Join(parts, ":")
	if len(joined) <= 200 {
		return joined
	}
	sum := sha256.Sum256([]byte(joined))
	return "import:" + hex.EncodeToString(sum[:])[:40]
}

func normalizeEpoch(value float64) int64 {
	switch {
	case value >= 1e17:
		return int64(value / 1e9)
	case value >= 1e14:
		return int64(value / 1e6)
	case value >= 1e11:
		return int64(value / 1e3)
	default:
		return int64(value)
	}
}

func parseTimestamp(v any) (int64, error) {
	text := stringVal(v)
	if text == "" {
		return 0, fmt.Errorf("empty timestamp")
	}
	if number, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) {
		seconds := normalizeEpoch(number)
		if seconds <= 0 {
			return 0, fmt.Errorf("timestamp must be positive")
		}
		return seconds, nil
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, text); err == nil {
			if parsed.Unix() <= 0 {
				return 0, fmt.Errorf("timestamp must be positive")
			}
			return parsed.Unix(), nil
		}
	}
	return 0, fmt.Errorf("unrecognized timestamp %q", text)
}

func splitURLParts(pathRaw, urlRaw, queryRaw, hostRaw string) (path, query, hostname string) {
	path = strings.TrimSpace(pathRaw)
	query = strings.TrimSpace(queryRaw)
	hostname = strings.TrimSpace(hostRaw)
	urlRaw = strings.TrimSpace(urlRaw)
	if strings.Contains(path, "://") && urlRaw == "" {
		urlRaw = path
		path = ""
	}
	if urlRaw != "" {
		if parsed, err := url.Parse(urlRaw); err == nil && parsed.Host != "" {
			if path == "" {
				path = parsed.Path
			}
			if query == "" {
				query = parsed.RawQuery
			}
			if hostname == "" {
				hostname = parsed.Hostname()
			}
		} else if path == "" {
			path = urlRaw
		}
	}
	if index := strings.IndexAny(path, "?#"); index >= 0 {
		tail := path[index:]
		path = path[:index]
		tail = strings.TrimPrefix(tail, "?")
		if fragment := strings.IndexByte(tail, '#'); fragment >= 0 {
			tail = tail[:fragment]
		}
		if query == "" {
			query = tail
		}
	}
	query = strings.TrimPrefix(strings.TrimSpace(query), "?")
	if strings.Contains(hostname, "://") {
		if parsed, err := url.Parse(hostname); err == nil {
			hostname = parsed.Hostname()
		}
	} else if withoutPort, _, err := net.SplitHostPort(hostname); err == nil {
		hostname = withoutPort
	}
	return path, query, strings.ToLower(strings.TrimSuffix(hostname, "."))
}

func referrerParts(rec map[string]any) (domain, path string) {
	domain = recordString(rec, "referrerdomain", "referrersource", "referrerhost")
	path = recordString(rec, "referrerpath")
	raw := recordString(rec, "referrer", "referrerurl")
	if raw != "" {
		if strings.Contains(raw, "://") {
			if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
				if domain == "" {
					domain = parsed.Hostname()
				}
				if path == "" {
					path = parsed.Path
				}
			}
		} else if strings.ContainsAny(raw, "/?#") {
			if parsed, err := url.Parse("//" + raw); err == nil && parsed.Host != "" {
				if domain == "" {
					domain = parsed.Hostname()
				}
				if path == "" {
					path = parsed.Path
				}
			}
		} else if domain == "" {
			domain = raw
		}
	}
	if strings.Contains(domain, "://") {
		if parsed, err := url.Parse(domain); err == nil {
			domain = parsed.Hostname()
		}
	}
	if withoutPort, _, err := net.SplitHostPort(domain); err == nil {
		domain = withoutPort
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), ".")), path
}

func decodeProps(raw any) (map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	switch value := raw.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for k, v := range value {
			out[k] = v
		}
		return out, nil
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return nil, nil
		}
		var out map[string]any
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		if err := decoder.Decode(&out); err != nil {
			return nil, err
		}
		return out, nil
	default:
		return map[string]any{"value": value}, nil
	}
}

func encodeProps(props map[string]any) string {
	if len(props) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(props)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func eventTypeValue(rec map[string]any, eventName string) (int, error) {
	if raw, ok := lookup(rec, "eventtype"); ok {
		text := strings.ToLower(stringVal(raw))
		switch text {
		case "pageview", "page_view", "1":
			return store.EventTypePageView, nil
		case "custom", "event", "2":
			return store.EventTypeCustom, nil
		case "link", "3":
			return store.EventTypeLink, nil
		case "pixel", "4":
			return store.EventTypePixel, nil
		case "performance", "perf", "5":
			return store.EventTypePerformance, nil
		}
		if number, err := strconv.Atoi(text); err == nil && number >= 1 && number <= 5 {
			return number, nil
		}
		return 0, fmt.Errorf("unsupported event type %q", text)
	}
	if eventName != "" {
		return store.EventTypeCustom, nil
	}
	return store.EventTypePageView, nil
}

func eventNameValue(rec map[string]any) string {
	name := recordString(rec, "eventname", "name", "event")
	if name == "" {
		return ""
	}
	switch strings.ToLower(name) {
	case "pageview", "page_view", "$pageview":
		return ""
	default:
		return name
	}
}

func optionalFloat(rec map[string]any, aliases ...string) *float64 {
	raw, ok := lookup(rec, aliases...)
	if !ok {
		return nil
	}
	number, err := strconv.ParseFloat(stringVal(raw), 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
		return nil
	}
	return &number
}

func normalizeDomain(raw string) string {
	return collect.NormalizeHost(raw)
}

var knownEventFields = map[string]struct{}{}
var ignoredEventFields = map[string]struct{}{}

func init() {
	for _, key := range []string{
		"websiteid", "siteid", "domain", "sitedomain", "sitename", "websitename",
		"sessionid", "visitorid", "distinctid", "userid", "visitid", "eventid", "id",
		"createdat", "timestamp", "time", "date", "datetime", "occurredat",
		"eventname", "name", "event", "eventtype",
		"urlpath", "path", "page", "urlpathname", "urlquery", "query", "url", "pageurl", "location",
		"pagetitle", "title", "hostname", "host",
		"referrerdomain", "referrersource", "referrerhost", "referrerpath", "referrer", "referrerurl",
		"utmsource", "utmmedium", "utmcampaign", "utmcontent", "utmterm",
		"tag", "props", "properties", "eventprops", "eventproperties", "data",
		"browser", "browsername", "os", "osname", "device", "devicetype", "screen",
		"language", "locale", "country", "countrycode", "region", "regionname", "city",
		"lcp", "inp", "cls", "fcp", "ttfb", "sessionprops",
	} {
		knownEventFields[key] = struct{}{}
	}
	for _, key := range []string{
		"updatedat", "createdby", "updatedby", "eventid", "websiteeventid", "projectid",
		"pageid", "entryurl", "exiturl", "bounce", "duration", "propsid", "eventdata",
		"dataid", "datakey", "datavalue", "sessiondata", "cityname", "regioncode",
		"countryname", "browserversion", "osversion",
	} {
		ignoredEventFields[normKey(key)] = struct{}{}
	}
}

func warnUnknownFields(rec map[string]any, warnings *warningSet) {
	for key := range rec {
		if key == "" {
			continue
		}
		if _, known := knownEventFields[key]; known {
			continue
		}
		if _, ignored := ignoredEventFields[key]; ignored {
			continue
		}
		warnings.Add("unmapped_field", fmt.Sprintf("field %q is not imported", key))
	}
}
