package analytics

import (
	"context"
	"fmt"
	"strings"

	"github.com/Motues/trickle/internal/store"
)

// VisitorQuery is the parameter set for one identified visitor profile. The
// distinct ID is exact and required; empty IDs never create a profile.
type VisitorQuery struct {
	DistinctID       string
	Page             int
	PageSize         int
	TimelinePage     int
	TimelinePageSize int
}

// VisitorTotals aggregates the linked activity of one distinct ID in the range.
type VisitorTotals struct {
	Sessions  int64 `json:"sessions"`
	Visits    int64 `json:"visits"`
	Pageviews int64 `json:"pageviews"`
	Events    int64 `json:"events"`
	FirstSeen int64 `json:"firstSeen"`
	LastSeen  int64 `json:"lastSeen"`
}

// VisitorProfile is the read-only cross-session view for one distinct ID.
// Sessions and the merged event timeline are paginated independently.
type VisitorProfile struct {
	DistinctID    string        `json:"distinctId"`
	Range         RangeInfo     `json:"range"`
	Totals        VisitorTotals `json:"totals"`
	Sessions      []SessionRow  `json:"sessions"`
	SessionPage   int           `json:"sessionPage"`
	SessionSize   int           `json:"sessionPageSize"`
	SessionTotal  int64         `json:"sessionTotal"`
	Timeline      []store.Event `json:"timeline"`
	TimelinePage  int           `json:"timelinePage"`
	TimelineSize  int           `json:"timelinePageSize"`
	TimelineTotal int64         `json:"timelineTotal"`
}

const (
	defaultVisitorPageSize     = 20
	maxVisitorPageSize         = 100
	defaultVisitorTimelineSize = 20
	maxVisitorTimelineSize     = 100
)

// VisitorProfile aggregates sessions linked by the same website-scoped
// distinct ID. It never merges session rows or changes UV/visit semantics.
func (s *Service) VisitorProfile(ctx context.Context, q Query, vq VisitorQuery) (*VisitorProfile, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	distinctID := strings.TrimSpace(vq.DistinctID)
	if distinctID == "" {
		return nil, fmt.Errorf("%w: distinctId is required", ErrInvalid)
	}
	if len(distinctID) > 200 {
		return nil, fmt.Errorf("%w: distinctId is longer than 200 characters", ErrInvalid)
	}
	if vq.Page <= 0 {
		vq.Page = 1
	}
	if vq.PageSize <= 0 {
		vq.PageSize = defaultVisitorPageSize
	}
	if vq.PageSize > maxVisitorPageSize {
		vq.PageSize = maxVisitorPageSize
	}
	if vq.TimelinePage <= 0 {
		vq.TimelinePage = 1
	}
	if vq.TimelinePageSize <= 0 {
		vq.TimelinePageSize = defaultVisitorTimelineSize
	}
	if vq.TimelinePageSize > maxVisitorTimelineSize {
		vq.TimelinePageSize = maxVisitorTimelineSize
	}

	w, _, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	// The distinct ID is always an outer AND constraint, never part of an OR
	// filter group, so filters cannot widen the visitor scope.
	w.add("s.distinct_id = ?", distinctID)
	if search, args := eventSearchClause(q.Search); search != "" {
		w.add(search, args...)
	}
	const from = ` FROM session s JOIN event e ON e.session_id = s.id AND e.website_id = s.website_id`

	profile := &VisitorProfile{
		DistinctID:   distinctID,
		Range:        q.RangeInfo(),
		Sessions:     []SessionRow{},
		SessionPage:  vq.Page,
		SessionSize:  vq.PageSize,
		Timeline:     []store.Event{},
		TimelinePage: vq.TimelinePage,
		TimelineSize: vq.TimelinePageSize,
	}

	var totalEvents int64
	if err := s.st.Reader().QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT e.session_id), COUNT(DISTINCT e.visit_id),
		        COALESCE(SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 0 ELSE 1 END), 0),
		        COUNT(*),
		        COALESCE(MIN(e.created_at), 0), COALESCE(MAX(e.created_at), 0)`+from+
			` WHERE `+w.sql(), w.args...).Scan(
		&profile.Totals.Sessions, &profile.Totals.Visits, &profile.Totals.Pageviews,
		&profile.Totals.Events, &totalEvents, &profile.Totals.FirstSeen, &profile.Totals.LastSeen,
	); err != nil {
		return nil, fmt.Errorf("analytics: visitor totals: %w", err)
	}
	profile.SessionTotal = profile.Totals.Sessions
	profile.TimelineTotal = totalEvents

	// Linked sessions, same row shape and ordering as the Sessions list.
	sessionQuery := `SELECT s.id, s.browser, s.os, s.device, s.screen, s.language,
			s.country, s.region, s.city, s.distinct_id, s.props, s.created_at,
			MAX(e.created_at) AS last_at,
			MIN(e.created_at) AS first_at,
			SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 1 ELSE 0 END) AS pageviews,
			SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 0 ELSE 1 END) AS events,
			COUNT(DISTINCT e.visit_id) AS visits
		FROM session s JOIN event e ON e.session_id = s.id AND e.website_id = s.website_id
		WHERE ` + w.sql() + `
		GROUP BY s.id
		ORDER BY last_at DESC, s.id DESC
		LIMIT ? OFFSET ?`
	sessionArgs := append(append([]any{}, w.args...), vq.PageSize, (vq.Page-1)*vq.PageSize)
	rows, err := s.st.Reader().QueryContext(ctx, sessionQuery, sessionArgs...)
	if err != nil {
		return nil, fmt.Errorf("analytics: visitor sessions: %w", err)
	}
	for rows.Next() {
		var r SessionRow
		var firstAt int64
		if err := rows.Scan(
			&r.ID, &r.Browser, &r.OS, &r.Device, &r.Screen, &r.Language,
			&r.Country, &r.Region, &r.City, &r.DistinctID, &r.Props, &r.CreatedAt,
			&r.LastAt, &firstAt, &r.Pageviews, &r.Events, &r.Visits,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan visitor session: %w", err)
		}
		r.Duration = r.LastAt - firstAt
		if r.Duration < 0 {
			r.Duration = 0
		}
		profile.Sessions = append(profile.Sessions, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: visitor session rows: %w", err)
	}
	rows.Close()

	// Merged activity timeline across every linked session, newest first.
	timelineQuery := `SELECT e.id, e.website_id, e.session_id, e.visit_id, e.created_at, e.event_type,
			e.url_path, e.url_query, e.page_title, e.hostname,
			` + attributedReferrerPathSQL + ` AS referrer_path,
			` + attributedReferrerDomainSQL + ` AS referrer_domain,
			e.utm_source, e.utm_medium, e.utm_campaign, e.utm_content, e.utm_term,
			e.gclid, e.fbclid, e.msclkid, e.ttclid, e.li_fat_id, e.twclid,
			e.event_name, e.tag, e.props, e.lcp, e.inp, e.cls, e.fcp, e.ttfb
		FROM event e JOIN session s ON s.id = e.session_id AND s.website_id = e.website_id
		WHERE ` + w.sql() + `
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT ? OFFSET ?`
	timelineArgs := append(append([]any{}, w.args...), vq.TimelinePageSize, (vq.TimelinePage-1)*vq.TimelinePageSize)
	eventRows, err := s.st.Reader().QueryContext(ctx, timelineQuery, timelineArgs...)
	if err != nil {
		return nil, fmt.Errorf("analytics: visitor timeline: %w", err)
	}
	for eventRows.Next() {
		event, err := scanEvent(eventRows)
		if err != nil {
			eventRows.Close()
			return nil, err
		}
		profile.Timeline = append(profile.Timeline, event)
	}
	if err := eventRows.Err(); err != nil {
		eventRows.Close()
		return nil, fmt.Errorf("analytics: visitor timeline rows: %w", err)
	}
	eventRows.Close()
	return profile, nil
}
