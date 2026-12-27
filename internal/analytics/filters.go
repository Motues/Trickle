package analytics

import (
	"fmt"
	"strings"
)

// channelSQL classifies a page view into a marketing channel. It is shared by
// the `channel` metric and the `channel` filter so drilling into a channel
// matches the same rows that were counted.
//
// Referrer attribution uses the visit's entry source when a later same-site
// page view was recorded without a referrer. Raw referrer columns stay on the
// event for debugging/export compatibility.
const attributedReferrerDomainSQL = `COALESCE(NULLIF(e.entry_referrer_domain, ''), e.referrer_domain)`
const attributedReferrerPathSQL = `COALESCE(NULLIF(e.entry_referrer_path, ''), e.referrer_path)`

const channelSQL = `CASE
	WHEN ` + attributedReferrerDomainSQL + ` = '' AND e.utm_source = '' AND e.utm_medium = '' THEN 'Direct'
	WHEN lower(e.utm_medium) IN ('cpc','ppc','paid','paidsearch','paid-search','sem','paid_search') THEN 'Paid Search'
	WHEN lower(e.utm_medium) IN ('display','banner','interstitial','cpm') THEN 'Display'
	WHEN lower(e.utm_medium) IN ('paid-social','paidsocial','paid_social') THEN 'Paid Social'
	WHEN lower(e.utm_medium) = 'email' OR lower(e.utm_medium) = 'newsletter'
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'mail.') = 1
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'mailchimp') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'sendgrid') > 0 THEN 'Email'
	WHEN instr(lower(` + attributedReferrerDomainSQL + `), 'google.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'bing.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'baidu.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'yahoo.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'duckduckgo.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'yandex.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'sogou.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'so.com') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'ecosia.') > 0 THEN 'Organic Search'
	WHEN instr(lower(` + attributedReferrerDomainSQL + `), 'facebook.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'instagram.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'twitter.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'x.com') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'linkedin.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'tiktok.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'reddit.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'pinterest.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'weibo.') > 0
		OR instr(lower(` + attributedReferrerDomainSQL + `), 'zhihu.') > 0 THEN 'Organic Social'
	WHEN ` + attributedReferrerDomainSQL + ` <> '' THEN 'Referral'
	ELSE 'Direct'
END`

// field describes one whitelisted filter/metric column. Attribute columns live
// on session, so queries using them must join it.
type field struct {
	expr    string
	session bool
}

var filterFields = map[string]field{
	"path":         {expr: "e.url_path"},
	"referrer":     {expr: attributedReferrerDomainSQL},
	"channel":      {expr: channelSQL},
	"country":      {expr: "s.country", session: true},
	"region":       {expr: "s.region", session: true},
	"city":         {expr: "s.city", session: true},
	"browser":      {expr: "s.browser", session: true},
	"os":           {expr: "s.os", session: true},
	"device":       {expr: "s.device", session: true},
	"screen":       {expr: "s.screen", session: true},
	"language":     {expr: "s.language", session: true},
	"hostname":     {expr: "e.hostname"},
	"event":        {expr: "e.event_name"},
	"tag":          {expr: "e.tag"},
	"utm_source":   {expr: "e.utm_source"},
	"utm_medium":   {expr: "e.utm_medium"},
	"utm_campaign": {expr: "e.utm_campaign"},
	"utm_content":  {expr: "e.utm_content"},
	"utm_term":     {expr: "e.utm_term"},
}

func (f Filter) validate() error {
	if _, _, err := filterFieldExpr(f.Field); err != nil {
		return err
	}
	switch f.Op {
	case "eq", "neq", "contains":
		if len(f.Value) > 500 {
			return fmt.Errorf("%w: filter value is longer than 500 characters", ErrInvalid)
		}
	case "in":
		values := splitInValues(f.Value)
		if len(values) == 0 {
			return fmt.Errorf("%w: empty in filter", ErrInvalid)
		}
		if len(values) > 20 {
			return fmt.Errorf("%w: in filter accepts at most 20 values", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: unknown filter operator %q", ErrInvalid, f.Op)
	}
	return nil
}

// ParseFilter parses one `field:op:value` query parameter.
func ParseFilter(raw string) (Filter, error) {
	parts := strings.SplitN(raw, ":", 3)
	if len(parts) != 3 {
		return Filter{}, fmt.Errorf("%w: filter must be field:op:value, got %q", ErrInvalid, raw)
	}
	f := Filter{
		Field: strings.TrimSpace(parts[0]),
		Op:    strings.ToLower(strings.TrimSpace(parts[1])),
		Value: strings.TrimSpace(parts[2]),
	}
	if err := f.validate(); err != nil {
		return Filter{}, err
	}
	return f, nil
}

func splitInValues(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// displayValue maps the sentinel display labels back to the stored empty
// string so clicking a "(not set)" row produces a working filter.
func displayValue(v string) string {
	switch v {
	case "(not set)", "(direct)":
		return ""
	default:
		return v
	}
}

func likePattern(v string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(v) + "%"
}

// clauses builds SQL predicates for the filters, returning whether any of them
// need the session join.
func filterClauses(filters []Filter) (clauses []string, args []any, needsSession bool, err error) {
	for _, f := range filters {
		expr, session, fieldErr := filterFieldExpr(f.Field)
		if fieldErr != nil {
			return nil, nil, false, fieldErr
		}
		if session {
			needsSession = true
		}
		switch f.Op {
		case "eq":
			clauses = append(clauses, expr+" = ?")
			args = append(args, displayValue(f.Value))
		case "neq":
			clauses = append(clauses, expr+" <> ?")
			args = append(args, displayValue(f.Value))
		case "contains":
			clauses = append(clauses, expr+` LIKE ? ESCAPE '\'`)
			args = append(args, likePattern(f.Value))
		case "in":
			values := splitInValues(f.Value)
			placeholders := make([]string, len(values))
			for i, v := range values {
				placeholders[i] = "?"
				args = append(args, displayValue(v))
			}
			clauses = append(clauses, expr+" IN ("+strings.Join(placeholders, ", ")+")")
		default:
			return nil, nil, false, fmt.Errorf("%w: unknown filter operator %q", ErrInvalid, f.Op)
		}
	}
	return clauses, args, needsSession, nil
}

// filterFieldExpr resolves a whitelisted field or a validated custom-property
// path (`prop.<key>[.<key>][.<key>]`) to a safe SQL expression.
func filterFieldExpr(name string) (expr string, session bool, err error) {
	if def, ok := filterFields[name]; ok {
		return def.expr, def.session, nil
	}
	if strings.HasPrefix(name, "prop.") {
		path, ok := propJSONPath(name)
		if !ok {
			return "", false, fmt.Errorf("%w: invalid custom property filter %q (use prop.<key> with letters, digits or underscore, up to 3 levels)", ErrInvalid, name)
		}
		return `COALESCE(CAST(json_extract(e.props, '` + path + `') AS TEXT), '')`, false, nil
	}
	if name == "entry" || name == "exit" {
		return "", false, fmt.Errorf("%w: %q cannot be used as a filter", ErrInvalid, name)
	}
	return "", false, fmt.Errorf("%w: unknown filter field %q", ErrInvalid, name)
}

// propJSONPath validates a custom property field and returns the SQLite JSON
// path. Only bounded alphanumeric/underscore segments are accepted so the path
// can never escape the JSON string literal or reach nested data unexpectedly.
func propJSONPath(field string) (string, bool) {
	const (
		maxSegments = 3
		maxSegment  = 40
	)
	if !strings.HasPrefix(field, "prop.") {
		return "", false
	}
	rest := strings.TrimPrefix(field, "prop.")
	if rest == "" || len(rest) > maxSegments*(maxSegment+1) {
		return "", false
	}
	segments := strings.Split(rest, ".")
	if len(segments) > maxSegments {
		return "", false
	}
	for _, segment := range segments {
		if segment == "" || len(segment) > maxSegment {
			return "", false
		}
		for _, r := range segment {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
				return "", false
			}
		}
	}
	return "$." + strings.Join(segments, "."), true
}

// eventSearch matches the free-text query used by stats/series/metrics/events.
func eventSearchClause(search string) (string, []any) {
	if search == "" {
		return "", nil
	}
	pattern := likePattern(search)
	return `(e.url_path LIKE ? ESCAPE '\' OR e.page_title LIKE ? ESCAPE '\' OR e.event_name LIKE ? ESCAPE '\' OR ` + attributedReferrerDomainSQL + ` LIKE ? ESCAPE '\')`,
		[]any{pattern, pattern, pattern, pattern}
}

// sessionSearch matches the free-text query on the sessions list.
func sessionSearchClause(search string) (string, []any) {
	if search == "" {
		return "", nil
	}
	pattern := likePattern(search)
	return `(s.id LIKE ? ESCAPE '\' OR s.country LIKE ? ESCAPE '\' OR s.city LIKE ? ESCAPE '\'
		OR s.browser LIKE ? ESCAPE '\' OR s.os LIKE ? ESCAPE '\' OR s.device LIKE ? ESCAPE '\'
		OR s.distinct_id LIKE ? ESCAPE '\')`,
		[]any{pattern, pattern, pattern, pattern, pattern, pattern, pattern}
}

// where accumulates predicates so query builders stay readable.
type where struct {
	clauses []string
	args    []any
}

func newWhere() *where { return &where{} }

func (w *where) add(clause string, args ...any) {
	if clause == "" {
		return
	}
	w.clauses = append(w.clauses, clause)
	w.args = append(w.args, args...)
}

func (w *where) sql() string {
	if len(w.clauses) == 0 {
		return ""
	}
	return strings.Join(w.clauses, " AND ")
}

// setArg replaces one bound argument in place. Used by keyset pagination to
// tighten the range end without rebuilding the filter list.
func (w *where) setArg(index int, arg any) {
	if index >= 0 && index < len(w.args) {
		w.args[index] = arg
	}
}

func (w *where) addAll(clauses []string, args []any) {
	w.clauses = append(w.clauses, clauses...)
	w.args = append(w.args, args...)
}

// baseWhere applies the universal site/time predicate plus filters.
func (q Query) baseWhere() (*where, bool, error) {
	w := newWhere()
	w.add("e.website_id = ?", q.WebsiteID)
	w.add("e.created_at >= ?", q.Start)
	w.add("e.created_at < ?", q.End)

	clauses, args, needsSession, err := filterClauses(q.Filters)
	if err != nil {
		return nil, false, err
	}
	w.addAll(clauses, args)
	return w, needsSession, nil
}

func joinSessionSQL(needed bool) string {
	if !needed {
		return ""
	}
	return " JOIN session s ON s.id = e.session_id AND s.website_id = e.website_id"
}
