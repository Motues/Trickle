package analytics

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MetricValue is one row of a dimension breakdown.
type MetricValue struct {
	Value    string `json:"value"`
	Count    int64  `json:"count"`
	Visitors int64  `json:"visitors"`
}

// MetricsQuery is the parameter set for a dimension breakdown.
type MetricsQuery struct {
	Type   string
	Limit  int
	Offset int
	Search string
}

const (
	defaultMetricsLimit = 20
	maxMetricsLimit     = 100
)

type metricDef struct {
	expr    string
	session bool
	// restriction is appended to the WHERE clause; the empty string means the
	// default pageview-only restriction.
	restriction string
	// entryExit selects the visit first/last page algorithm.
	entryExit bool
}

func metricSpec(typ string) (metricDef, error) {
	if strings.HasPrefix(typ, "prop.") {
		path, ok := propJSONPath(typ)
		if !ok {
			return metricDef{}, fmt.Errorf("%w: invalid custom property metric %q (use prop.<key> with letters, digits or underscore, up to 3 levels)", ErrInvalid, typ)
		}
		return metricDef{
			expr:        `COALESCE(CAST(json_extract(e.props, '` + path + `') AS TEXT), '(not set)')`,
			restriction: `e.event_type = 2 AND json_valid(e.props) = 1 AND e.props <> '{}'`,
		}, nil
	}
	switch typ {
	case "path", "entry", "exit":
		return metricDef{expr: `COALESCE(NULLIF(e.url_path, ''), '(not set)')`, entryExit: typ != "path"}, nil
	case "referrer":
		return metricDef{expr: `COALESCE(NULLIF(` + attributedReferrerDomainSQL + `, ''), '(direct)')`}, nil
	case "channel":
		return metricDef{expr: channelSQL}, nil
	case "country":
		return metricDef{expr: `COALESCE(NULLIF(s.country, ''), '(not set)')`, session: true}, nil
	case "region":
		return metricDef{expr: `COALESCE(NULLIF(s.region, ''), '(not set)')`, session: true}, nil
	case "city":
		return metricDef{expr: `COALESCE(NULLIF(s.city, ''), '(not set)')`, session: true}, nil
	case "browser":
		return metricDef{expr: `COALESCE(NULLIF(s.browser, ''), '(not set)')`, session: true}, nil
	case "os":
		return metricDef{expr: `COALESCE(NULLIF(s.os, ''), '(not set)')`, session: true}, nil
	case "device":
		return metricDef{expr: `COALESCE(NULLIF(s.device, ''), '(not set)')`, session: true}, nil
	case "screen":
		return metricDef{expr: `COALESCE(NULLIF(s.screen, ''), '(not set)')`, session: true}, nil
	case "language":
		return metricDef{expr: `COALESCE(NULLIF(s.language, ''), '(not set)')`, session: true}, nil
	case "hostname":
		return metricDef{expr: `COALESCE(NULLIF(e.hostname, ''), '(not set)')`}, nil
	case "event":
		return metricDef{expr: `e.event_name`, restriction: `e.event_type = 2 AND e.event_name <> ''`}, nil
	case "tag":
		return metricDef{expr: `COALESCE(NULLIF(e.tag, ''), '(not set)')`, restriction: `e.tag <> ''`}, nil
	case "utm_source":
		return metricDef{expr: `COALESCE(NULLIF(e.utm_source, ''), '(not set)')`}, nil
	case "utm_medium":
		return metricDef{expr: `COALESCE(NULLIF(e.utm_medium, ''), '(not set)')`}, nil
	case "utm_campaign":
		return metricDef{expr: `COALESCE(NULLIF(e.utm_campaign, ''), '(not set)')`}, nil
	case "utm_content":
		return metricDef{expr: `COALESCE(NULLIF(e.utm_content, ''), '(not set)')`}, nil
	case "utm_term":
		return metricDef{expr: `COALESCE(NULLIF(e.utm_term, ''), '(not set)')`}, nil
	case "gclid":
		return metricDef{expr: `COALESCE(NULLIF(` + gclidAttrSQL + `, ''), '(not set)')`}, nil
	case "fbclid":
		return metricDef{expr: `COALESCE(NULLIF(` + fbclidAttrSQL + `, ''), '(not set)')`}, nil
	case "msclkid":
		return metricDef{expr: `COALESCE(NULLIF(` + msclkidAttrSQL + `, ''), '(not set)')`}, nil
	case "ttclid":
		return metricDef{expr: `COALESCE(NULLIF(` + ttclidAttrSQL + `, ''), '(not set)')`}, nil
	case "li_fat_id":
		return metricDef{expr: `COALESCE(NULLIF(` + liFatIDAttrSQL + `, ''), '(not set)')`}, nil
	case "twclid":
		return metricDef{expr: `COALESCE(NULLIF(` + twclidAttrSQL + `, ''), '(not set)')`}, nil
	default:
		return metricDef{}, fmt.Errorf("%w: unknown metric type %q", ErrInvalid, typ)
	}
}

// Metrics returns the top values of one dimension, ordered by event count.
func (s *Service) Metrics(ctx context.Context, q Query, mq MetricsQuery) ([]MetricValue, error) {
	s.noteQuery("metrics:" + mq.Type)
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}

	spec, err := metricSpec(mq.Type)
	if err != nil {
		return nil, err
	}
	if mq.Limit <= 0 {
		mq.Limit = defaultMetricsLimit
	}
	if mq.Limit > maxMetricsLimit {
		mq.Limit = maxMetricsLimit
	}
	if mq.Offset < 0 {
		mq.Offset = 0
	}
	if mq.Search != "" {
		mq.Search = truncateString(mq.Search, 200)
	}

	// The metric type itself may need the session join; filters may too.
	base, filterNeedsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	needsSession := spec.session || filterNeedsSession

	var (
		query string
		args  []any
	)

	if spec.entryExit {
		rank := "rn_first"
		if mq.Type == "exit" {
			rank = "rn_last"
		}
		query = `WITH ranked AS (
				SELECT ` + spec.expr + ` AS value,
				       e.session_id,
				       ROW_NUMBER() OVER (PARTITION BY e.visit_id ORDER BY e.created_at ASC, e.id ASC) AS rn_first,
				       ROW_NUMBER() OVER (PARTITION BY e.visit_id ORDER BY e.created_at DESC, e.id DESC) AS rn_last
				FROM event e` + joinSessionSQL(needsSession) + `
				WHERE ` + base.sql() + ` AND e.event_type NOT IN (2, 5)
			)
			SELECT value, COUNT(*) AS count, COUNT(DISTINCT session_id) AS visitors
			FROM ranked
			WHERE ` + rank + ` = 1`
		args = append(args, base.args...)
		if mq.Search != "" {
			query += ` AND value LIKE ? ESCAPE '\'`
			args = append(args, likePattern(mq.Search))
		}
		query += ` GROUP BY value ORDER BY count DESC, value ASC LIMIT ? OFFSET ?`
		args = append(args, mq.Limit, mq.Offset)
	} else {
		query = `SELECT ` + spec.expr + ` AS value,
				COUNT(*) AS count,
				COUNT(DISTINCT e.session_id) AS visitors
			FROM event e` + joinSessionSQL(needsSession) + `
			WHERE ` + base.sql()
		args = append(args, base.args...)
		if spec.restriction != "" {
			query += ` AND ` + spec.restriction
		} else {
			query += ` AND e.event_type NOT IN (2, 5)`
		}
		if mq.Search != "" {
			query += ` AND ` + spec.expr + ` LIKE ? ESCAPE '\'`
			args = append(args, likePattern(mq.Search))
		}
		query += ` GROUP BY value ORDER BY count DESC, value ASC LIMIT ? OFFSET ?`
		args = append(args, mq.Limit, mq.Offset)
	}

	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: metrics %s: %w", mq.Type, err)
	}
	defer rows.Close()

	values := make([]MetricValue, 0, mq.Limit)
	for rows.Next() {
		var v MetricValue
		if err := rows.Scan(&v.Value, &v.Count, &v.Visitors); err != nil {
			return nil, fmt.Errorf("analytics: scan metrics: %w", err)
		}
		values = append(values, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: metrics %s: %w", mq.Type, err)
	}
	return values, nil
}

func truncateString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	// Cut at a UTF-8 rune boundary instead of slicing through a multi-byte
	// character; SQLite rejects invalid UTF-8 in text parameters.
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
