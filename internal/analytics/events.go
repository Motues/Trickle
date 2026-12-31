package analytics

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Motues/trickle/internal/store"
)

// EventsQuery is the parameter set for the event log.
type EventsQuery struct {
	Page     int
	PageSize int
	// Cursor is the opaque keyset position from a previous response. When set,
	// it takes precedence over Page and avoids OFFSET scans on deep pages.
	Cursor string
	// Event restricts to one exact custom event name.
	Event  string
	Type   string // all (default), pageview, custom, performance
	Search string
}

// EventsPage is a paginated event list.
type EventsPage struct {
	Data       []store.Event `json:"data"`
	Page       int           `json:"page"`
	PageSize   int           `json:"pageSize"`
	Total      int64         `json:"total"`
	NextCursor string        `json:"nextCursor,omitempty"`
	Range      RangeInfo     `json:"range"`
}

const (
	defaultEventsPageSize = 50
	maxEventsPageSize     = 200
)

// Events returns the event log, newest first.
func (s *Service) Events(ctx context.Context, q Query, eq EventsQuery) (*EventsPage, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	if eq.Page <= 0 {
		eq.Page = 1
	}
	if eq.PageSize <= 0 {
		eq.PageSize = defaultEventsPageSize
	}
	if eq.PageSize > maxEventsPageSize {
		eq.PageSize = maxEventsPageSize
	}
	if eq.Search != "" {
		eq.Search = truncateString(eq.Search, 200)
	}

	w, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	if eq.Event != "" {
		w.add("e.event_name = ?", eq.Event)
	}
	switch eq.Type {
	case "", "all":
	case "pageview":
		w.add("e.event_type NOT IN (2, 5)")
	case "custom":
		w.add("e.event_type = 2")
	case "performance":
		w.add("e.event_type = 5")
	default:
		return nil, fmt.Errorf("%w: unknown event type %q", ErrInvalid, eq.Type)
	}
	if search, args := eventSearchClause(eq.Search); search != "" {
		w.add(search, args...)
	}

	join := joinSessionSQL(needsSession)

	var total int64
	countQuery := `SELECT COUNT(*) FROM event e` + join + ` WHERE ` + w.sql()
	if err := s.st.Reader().QueryRowContext(ctx, countQuery, w.args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("analytics: count events: %w", err)
	}

	cursor := eq.Cursor != ""
	offset := 0
	if cursor {
		pos, err := decodeEventCursor(eq.Cursor)
		if err != nil {
			return nil, err
		}
		// baseWhere always places the range bounds at indexes 1 and 2. Tighten
		// the upper bound to the cursor's timestamp so the index scan stops at
		// the last returned page instead of scanning the whole range; the id
		// tie-breaker narrows rows sharing that timestamp.
		if pos.CreatedAt < q.End {
			w.setArg(2, pos.CreatedAt+1)
			w.add("(e.created_at < ? OR e.id < ?)", pos.CreatedAt, pos.ID)
		}
	} else {
		offset = (eq.Page - 1) * eq.PageSize
	}
	limit := eq.PageSize + 1
	listQuery := `SELECT e.id, e.website_id, e.session_id, e.visit_id, e.created_at, e.event_type,
			e.url_path, e.url_query, e.page_title, e.hostname,
			` + attributedReferrerPathSQL + ` AS referrer_path,
			` + attributedReferrerDomainSQL + ` AS referrer_domain,
			e.utm_source, e.utm_medium, e.utm_campaign, e.utm_content, e.utm_term,
			e.gclid, e.fbclid, e.msclkid, e.ttclid, e.li_fat_id, e.twclid,
			e.event_name, e.tag, e.props, e.lcp, e.inp, e.cls, e.fcp, e.ttfb
		FROM event e` + join + `
		WHERE ` + w.sql() + `
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT ?`
	args := append(append([]any{}, w.args...), limit)
	if !cursor {
		listQuery += ` OFFSET ?`
		args = append(args, offset)
	}

	s.noteSQL(listQuery, args)
	rows, err := s.st.Reader().QueryContext(ctx, listQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: list events: %w", err)
	}
	defer rows.Close()

	events := make([]store.Event, 0, limit)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: list events: %w", err)
	}
	nextCursor := ""
	if len(events) > eq.PageSize {
		events = events[:eq.PageSize]
		last := events[len(events)-1]
		nextCursor = encodeEventCursor(last.CreatedAt, last.ID)
	}

	return &EventsPage{
		Data:       events,
		Page:       eq.Page,
		PageSize:   eq.PageSize,
		Total:      total,
		NextCursor: nextCursor,
		Range:      q.RangeInfo(),
	}, nil
}

func scanEvent(rows *sql.Rows) (store.Event, error) {
	var e store.Event
	var lcp, inp, cls, fcp, ttfb sql.NullFloat64
	err := rows.Scan(
		&e.ID, &e.WebsiteID, &e.SessionID, &e.VisitID, &e.CreatedAt, &e.EventType,
		&e.URLPath, &e.URLQuery, &e.PageTitle, &e.Hostname,
		&e.ReferrerPath, &e.ReferrerDomain,
		&e.UTMSource, &e.UTMMedium, &e.UTMCampaign, &e.UTMContent, &e.UTMTerm,
		&e.Gclid, &e.Fbclid, &e.Msclkid, &e.Ttclid, &e.LiFatID, &e.Twclid,
		&e.EventName, &e.Tag, &e.Props,
		&lcp, &inp, &cls, &fcp, &ttfb,
	)
	if err != nil {
		return store.Event{}, fmt.Errorf("analytics: scan event: %w", err)
	}
	e.LCP = nullFloat(lcp)
	e.INP = nullFloat(inp)
	e.CLS = nullFloat(cls)
	e.FCP = nullFloat(fcp)
	e.TTFB = nullFloat(ttfb)
	return e, nil
}

func nullFloat(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}
