package analytics

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Motues/trickle/internal/store"
)

// SessionsQuery is the parameter set for the visitor log.
type SessionsQuery struct {
	Page     int
	PageSize int
	// Cursor is the opaque keyset position from a previous response. When set,
	// it takes precedence over Page and avoids OFFSET scans on deep pages.
	Cursor string
	Search string
}

// SessionRow is one visitor in the sessions table.
type SessionRow struct {
	ID         string `json:"id"`
	Browser    string `json:"browser"`
	OS         string `json:"os"`
	Device     string `json:"device"`
	Screen     string `json:"screen"`
	Language   string `json:"language"`
	Country    string `json:"country"`
	Region     string `json:"region"`
	City       string `json:"city"`
	DistinctID string `json:"distinctId"`
	Props      string `json:"props"`
	CreatedAt  int64  `json:"createdAt"`
	LastAt     int64  `json:"lastAt"`
	Pageviews  int64  `json:"pageviews"`
	Events     int64  `json:"events"`
	Visits     int64  `json:"visits"`
	Duration   int64  `json:"duration"`
}

// SessionsPage is a paginated visitor list.
type SessionsPage struct {
	Data       []SessionRow `json:"data"`
	Page       int          `json:"page"`
	PageSize   int          `json:"pageSize"`
	Total      int64        `json:"total"`
	NextCursor string       `json:"nextCursor,omitempty"`
	Range      RangeInfo    `json:"range"`
}

const (
	defaultSessionsPageSize = 20
	maxSessionsPageSize     = 100
)

// Sessions lists visitors that produced events in the range, most recent
// activity first.
func (s *Service) Sessions(ctx context.Context, q Query, sq SessionsQuery) (*SessionsPage, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	if sq.Page <= 0 {
		sq.Page = 1
	}
	if sq.PageSize <= 0 {
		sq.PageSize = defaultSessionsPageSize
	}
	if sq.PageSize > maxSessionsPageSize {
		sq.PageSize = maxSessionsPageSize
	}
	if sq.Search != "" {
		sq.Search = truncateString(sq.Search, 200)
	}

	w, _, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	if search, args := sessionSearchClause(sq.Search); search != "" {
		w.add(search, args...)
	}

	const join = ` JOIN event e ON e.session_id = s.id AND e.website_id = s.website_id`

	var total int64
	countQuery := `SELECT COUNT(DISTINCT e.session_id) FROM session s` + join + ` WHERE ` + w.sql()
	if err := s.st.Reader().QueryRowContext(ctx, countQuery, w.args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("analytics: count sessions: %w", err)
	}

	query := `SELECT s.id, s.browser, s.os, s.device, s.screen, s.language,
			s.country, s.region, s.city, s.distinct_id, s.props, s.created_at,
			MAX(e.created_at) AS last_at,
			MIN(e.created_at) AS first_at,
			SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 1 ELSE 0 END) AS pageviews,
			SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 0 ELSE 1 END) AS events,
			COUNT(DISTINCT e.visit_id) AS visits
		FROM session s` + join + `
		WHERE ` + w.sql() + `
		GROUP BY s.id`
	args := append([]any{}, w.args...)
	cursor := sq.Cursor != ""
	if cursor {
		pos, err := decodeSessionCursor(sq.Cursor)
		if err != nil {
			return nil, err
		}
		// The cursor follows the grouped result order: last activity, then id.
		query += `
		HAVING (MAX(e.created_at) < ? OR (MAX(e.created_at) = ? AND s.id < ?))`
		args = append(args, pos.LastAt, pos.LastAt, pos.ID)
	}
	limit := sq.PageSize + 1
	query += `
		ORDER BY last_at DESC, s.id DESC
		LIMIT ?`
	args = append(args, limit)
	if !cursor {
		offset := (sq.Page - 1) * sq.PageSize
		query += ` OFFSET ?`
		args = append(args, offset)
	}

	s.noteSQL(query, args)
	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: list sessions: %w", err)
	}
	defer rows.Close()

	sessions := make([]SessionRow, 0, limit)
	for rows.Next() {
		var r SessionRow
		var firstAt int64
		if err := rows.Scan(
			&r.ID, &r.Browser, &r.OS, &r.Device, &r.Screen, &r.Language,
			&r.Country, &r.Region, &r.City, &r.DistinctID, &r.Props, &r.CreatedAt,
			&r.LastAt, &firstAt, &r.Pageviews, &r.Events, &r.Visits,
		); err != nil {
			return nil, fmt.Errorf("analytics: scan session: %w", err)
		}
		r.Duration = r.LastAt - firstAt
		if r.Duration < 0 {
			r.Duration = 0
		}
		sessions = append(sessions, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: list sessions: %w", err)
	}
	nextCursor := ""
	if len(sessions) > sq.PageSize {
		sessions = sessions[:sq.PageSize]
		last := sessions[len(sessions)-1]
		nextCursor = encodeSessionCursor(last.LastAt, last.ID)
	}

	return &SessionsPage{
		Data:       sessions,
		Page:       sq.Page,
		PageSize:   sq.PageSize,
		Total:      total,
		NextCursor: nextCursor,
		Range:      q.RangeInfo(),
	}, nil
}

// SessionVisit groups the events of one visit for the session detail timeline.
type SessionVisit struct {
	ID        string `json:"id"`
	StartAt   int64  `json:"startAt"`
	EndAt     int64  `json:"endAt"`
	Pageviews int64  `json:"pageviews"`
	Events    int64  `json:"events"`
	Entry     string `json:"entry"`
	Exit      string `json:"exit"`
}

// SessionDetail is the session drawer payload.
type SessionDetail struct {
	Session store.Session  `json:"session"`
	Visits  []SessionVisit `json:"visits"`
	Events  []store.Event  `json:"events"`
}

// Session returns one session and its full event timeline. The session must
// belong to the website; otherwise it reports ErrNotFound.
func (s *Service) Session(ctx context.Context, websiteID, sessionID string) (*SessionDetail, error) {
	if websiteID == "" || sessionID == "" {
		return nil, fmt.Errorf("%w: missing session id", ErrInvalid)
	}

	var session store.Session
	err := s.st.Reader().QueryRowContext(ctx,
		`SELECT id, website_id, browser, os, device, screen, language,
		        country, region, city, distinct_id, props, created_at
		 FROM session WHERE id = ? AND website_id = ?`,
		sessionID, websiteID,
	).Scan(
		&session.ID, &session.WebsiteID, &session.Browser, &session.OS, &session.Device,
		&session.Screen, &session.Language, &session.Country, &session.Region, &session.City,
		&session.DistinctID, &session.Props, &session.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: session %s", ErrNotFound, sessionID)
		}
		return nil, fmt.Errorf("analytics: get session: %w", err)
	}

	rows, err := s.st.Reader().QueryContext(ctx,
		`SELECT e.id, e.website_id, e.session_id, e.visit_id, e.created_at, e.event_type,
		        e.url_path, e.url_query, e.page_title, e.hostname,
		        `+attributedReferrerPathSQL+` AS referrer_path,
		        `+attributedReferrerDomainSQL+` AS referrer_domain,
		        e.utm_source, e.utm_medium, e.utm_campaign, e.utm_content, e.utm_term,
		        e.gclid, e.fbclid, e.msclkid, e.ttclid, e.li_fat_id, e.twclid,
		        e.event_name, e.tag, e.props, e.lcp, e.inp, e.cls, e.fcp, e.ttfb
		 FROM event e
		 WHERE e.website_id = ? AND e.session_id = ?
		 ORDER BY e.created_at ASC, e.id ASC
		 LIMIT 1000`,
		websiteID, sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("analytics: session events: %w", err)
	}
	defer rows.Close()

	detail := &SessionDetail{Session: session, Visits: []SessionVisit{}, Events: []store.Event{}}
	visitIndex := make(map[string]int)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		detail.Events = append(detail.Events, event)

		idx, ok := visitIndex[event.VisitID]
		if !ok {
			idx = len(detail.Visits)
			visitIndex[event.VisitID] = idx
			detail.Visits = append(detail.Visits, SessionVisit{
				ID:      event.VisitID,
				StartAt: event.CreatedAt,
				EndAt:   event.CreatedAt,
			})
		}
		visit := &detail.Visits[idx]
		if event.CreatedAt < visit.StartAt {
			visit.StartAt = event.CreatedAt
		}
		if event.CreatedAt > visit.EndAt {
			visit.EndAt = event.CreatedAt
		}
		if event.EventType == store.EventTypeCustom || event.EventType == store.EventTypePerformance {
			visit.Events++
		} else {
			visit.Pageviews++
			if visit.Entry == "" {
				visit.Entry = event.URLPath
			}
			visit.Exit = event.URLPath
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: session events: %w", err)
	}

	for i := range detail.Visits {
		if detail.Visits[i].Entry == "" {
			detail.Visits[i].Entry = "(not set)"
		}
		if detail.Visits[i].Exit == "" {
			detail.Visits[i].Exit = "(not set)"
		}
	}

	return detail, nil
}
