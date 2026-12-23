package analytics

import (
	"context"
	"fmt"
	"strings"
)

// PropertyValue is one value of a custom event property.
type PropertyValue struct {
	Value    string `json:"value"`
	Count    int64  `json:"count"`
	Visitors int64  `json:"visitors"`
}

// PropertyKey is one custom event property key with its most common values.
type PropertyKey struct {
	Key      string          `json:"key"`
	Count    int64           `json:"count"`
	Visitors int64           `json:"visitors"`
	Values   []PropertyValue `json:"values"`
}

const (
	defaultPropertyKeysLimit = 20
	maxPropertyKeysLimit     = 50
	propertyValuesLimit      = 10
)

// EventProperties lists property keys and top values for one custom event in
// the range. Property names and values are read with SQLite's JSON functions;
// values are bounded by keys limit and a fixed per-key value limit.
func (s *Service) EventProperties(ctx context.Context, q Query, event string, limit int) ([]PropertyKey, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	event = strings.TrimSpace(event)
	if event == "" {
		return nil, fmt.Errorf("%w: event is required", ErrInvalid)
	}
	if len(event) > 200 {
		event = truncateString(event, 200)
	}
	if limit <= 0 {
		limit = defaultPropertyKeysLimit
	}
	if limit > maxPropertyKeysLimit {
		limit = maxPropertyKeysLimit
	}

	base, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	base.add("e.event_type = 2")
	base.add("e.event_name = ?", event)
	base.add("e.props <> '{}'")
	base.add("json_valid(e.props) = 1")
	join := joinSessionSQL(needsSession)

	keyQuery := `SELECT CAST(j.key AS TEXT) AS key, COUNT(*) AS count, COUNT(DISTINCT e.session_id) AS visitors
		FROM event e` + join + `
		CROSS JOIN json_each(e.props) AS j
		WHERE ` + base.sql() + `
		GROUP BY CAST(j.key AS TEXT)
		ORDER BY count DESC, key ASC
		LIMIT ?`
	rows, err := s.st.Reader().QueryContext(ctx, keyQuery, append(append([]any{}, base.args...), limit)...)
	if err != nil {
		return nil, fmt.Errorf("analytics: event properties: %w", err)
	}
	keys := make([]PropertyKey, 0, limit)
	for rows.Next() {
		var k PropertyKey
		if err := rows.Scan(&k.Key, &k.Count, &k.Visitors); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan event property key: %w", err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: event properties: %w", err)
	}
	rows.Close()

	valueQuery := `SELECT COALESCE(CAST(j.value AS TEXT), '(not set)') AS value,
			COUNT(*) AS count, COUNT(DISTINCT e.session_id) AS visitors
		FROM event e` + join + `
		CROSS JOIN json_each(e.props) AS j
		WHERE ` + base.sql() + ` AND CAST(j.key AS TEXT) = ?
		GROUP BY j.value
		ORDER BY count DESC, value ASC
		LIMIT ?`
	for i := range keys {
		args := append([]any{}, base.args...)
		args = append(args, keys[i].Key, propertyValuesLimit)
		rows, err := s.st.Reader().QueryContext(ctx, valueQuery, args...)
		if err != nil {
			return nil, fmt.Errorf("analytics: event property values: %w", err)
		}
		values := make([]PropertyValue, 0, propertyValuesLimit)
		for rows.Next() {
			var v PropertyValue
			if err := rows.Scan(&v.Value, &v.Count, &v.Visitors); err != nil {
				rows.Close()
				return nil, fmt.Errorf("analytics: scan event property value: %w", err)
			}
			values = append(values, v)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: event property values: %w", err)
		}
		rows.Close()
		keys[i].Values = values
	}
	return keys, nil
}
