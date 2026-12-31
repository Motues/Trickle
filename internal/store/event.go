package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	sessionColumns = 13
	eventColumns   = 46

	// insertChunk keeps a single INSERT statement well below SQLite's
	// variable limit (32766) while keeping commits few.
	insertChunk = 100
)

// WriteBatch appends sessions and events in one transaction. It is the only
// write path used by the collector: a session row is inserted on first sight
// and later batches only fill attributes that are still empty (for example
// after a GeoIP lookup failed once); events are never updated, which keeps
// SQLite's single writer fast.
//
// Callers should batch 100-500 events per call.
func (s *Store) WriteBatch(ctx context.Context, sessions []Session, events []Event) error {
	if len(sessions) == 0 && len(events) == 0 {
		return nil
	}

	now := time.Now().Unix()

	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin batch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(sessions) > 0 {
		if err := insertSessions(ctx, tx, dedupeSessions(sessions), now); err != nil {
			return err
		}
	}
	if len(events) > 0 {
		sources, err := resolveVisitSources(ctx, tx, events, now)
		if err != nil {
			return err
		}
		if err := insertEvents(ctx, tx, events, sources, now); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit batch: %w", err)
	}
	return nil
}

// InsertEvent is the single-event convenience wrapper around WriteBatch.
func (s *Store) InsertEvent(ctx context.Context, e Event) error {
	return s.WriteBatch(ctx, nil, []Event{e})
}

// dedupeSessions drops repeated session IDs from one batch. Duplicates are
// merged instead of discarded so attributes that were empty in the first copy
// can still be filled by a later request in the same batch; the first copy
// wins for every non-empty field, and identity/props keep the first values.
func dedupeSessions(in []Session) []Session {
	seen := make(map[string]int, len(in))
	out := make([]Session, 0, len(in))
	for _, ss := range in {
		if idx, ok := seen[ss.ID]; ok {
			mergeSessionAttributes(&out[idx], ss)
			continue
		}
		seen[ss.ID] = len(out)
		out = append(out, ss)
	}
	return out
}

// mergeSessionAttributes fills only empty client/geo attributes of dst from
// src. Fields with already-confirmed values, and fields with their own write
// semantics (distinct_id, props, created_at, website_id), are left untouched.
func mergeSessionAttributes(dst *Session, src Session) {
	if dst.Browser == "" {
		dst.Browser = src.Browser
	}
	if dst.OS == "" {
		dst.OS = src.OS
	}
	if dst.Device == "" {
		dst.Device = src.Device
	}
	if dst.Screen == "" {
		dst.Screen = src.Screen
	}
	if dst.Language == "" {
		dst.Language = src.Language
	}
	if dst.Country == "" {
		dst.Country = src.Country
	}
	if dst.Region == "" {
		dst.Region = src.Region
	}
	if dst.City == "" {
		dst.City = src.City
	}
}

// sessionConflictSQL fills empty attributes of an existing session without
// overwriting values that were already confirmed. The WHERE clause makes
// SQLite skip the row update when nothing would change, avoiding needless
// writes for the common case of repeated page views of a known session.
const sessionConflictSQL = ` ON CONFLICT (id) DO UPDATE SET
			browser = CASE WHEN COALESCE(session.browser, '') = '' THEN excluded.browser ELSE session.browser END,
			os = CASE WHEN COALESCE(session.os, '') = '' THEN excluded.os ELSE session.os END,
			device = CASE WHEN COALESCE(session.device, '') = '' THEN excluded.device ELSE session.device END,
			screen = CASE WHEN COALESCE(session.screen, '') = '' THEN excluded.screen ELSE session.screen END,
			language = CASE WHEN COALESCE(session.language, '') = '' THEN excluded.language ELSE session.language END,
			country = CASE WHEN COALESCE(session.country, '') = '' THEN excluded.country ELSE session.country END,
			region = CASE WHEN COALESCE(session.region, '') = '' THEN excluded.region ELSE session.region END,
			city = CASE WHEN COALESCE(session.city, '') = '' THEN excluded.city ELSE session.city END
		WHERE session.website_id = excluded.website_id AND (
			(COALESCE(session.browser, '') = '' AND COALESCE(excluded.browser, '') <> '')
			OR (COALESCE(session.os, '') = '' AND COALESCE(excluded.os, '') <> '')
			OR (COALESCE(session.device, '') = '' AND COALESCE(excluded.device, '') <> '')
			OR (COALESCE(session.screen, '') = '' AND COALESCE(excluded.screen, '') <> '')
			OR (COALESCE(session.language, '') = '' AND COALESCE(excluded.language, '') <> '')
			OR (COALESCE(session.country, '') = '' AND COALESCE(excluded.country, '') <> '')
			OR (COALESCE(session.region, '') = '' AND COALESCE(excluded.region, '') <> '')
			OR (COALESCE(session.city, '') = '' AND COALESCE(excluded.city, '') <> '')
		)`

func insertSessions(ctx context.Context, tx *sql.Tx, sessions []Session, now int64) error {
	for start := 0; start < len(sessions); start += insertChunk {
		end := min(start+insertChunk, len(sessions))
		chunk := sessions[start:end]

		var b strings.Builder
		b.WriteString(`INSERT INTO session
			(id, website_id, browser, os, device, screen, language, country, region, city, distinct_id, props, created_at)
			VALUES `)
		b.WriteString(placeholders(len(chunk), sessionColumns))
		b.WriteString(sessionConflictSQL)

		args := make([]any, 0, len(chunk)*sessionColumns)
		for _, ss := range chunk {
			createdAt := ss.CreatedAt
			if createdAt == 0 {
				createdAt = now
			}
			props := ss.Props
			if props == "" {
				props = "{}"
			}
			args = append(args,
				ss.ID, ss.WebsiteID, ss.Browser, ss.OS, ss.Device, ss.Screen,
				ss.Language, ss.Country, ss.Region, ss.City, ss.DistinctID,
				props, createdAt,
			)
		}

		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return fmt.Errorf("store: insert sessions: %w", err)
		}
	}
	return nil
}

func insertEvents(ctx context.Context, tx *sql.Tx, events []Event, sources []visitSource, now int64) error {
	for start := 0; start < len(events); start += insertChunk {
		end := min(start+insertChunk, len(events))
		chunk := events[start:end]

		var b strings.Builder
		b.WriteString(`INSERT INTO event
			(website_id, session_id, visit_id, created_at, event_type, url_path, url_query,
			 page_title, hostname, referrer_path, referrer_domain, entry_referrer_path,
			 entry_referrer_domain, entry_utm_source, entry_utm_medium, entry_utm_campaign,
			 entry_utm_content, entry_utm_term,
			 entry_gclid, entry_fbclid, entry_msclkid, entry_ttclid, entry_li_fat_id, entry_twclid,
			 ai_provider, ai_channel, ai_detection,
			 utm_source, utm_medium,
			 utm_campaign, utm_content, utm_term,
			 gclid, fbclid, msclkid, ttclid, li_fat_id, twclid,
			 event_name, tag, props, lcp, inp, cls, fcp, ttfb)
			VALUES `)
		b.WriteString(placeholders(len(chunk), eventColumns))

		args := make([]any, 0, len(chunk)*eventColumns)
		for index := start; index < end; index++ {
			e := events[index]
			source := sources[index]
			createdAt := e.CreatedAt
			if createdAt == 0 {
				createdAt = now
			}
			eventType := e.EventType
			if eventType == 0 {
				eventType = EventTypePageView
			}
			props := e.Props
			if props == "" {
				props = "{}"
			}
			args = append(args,
				e.WebsiteID, e.SessionID, e.VisitID, createdAt, eventType,
				e.URLPath, e.URLQuery, e.PageTitle, e.Hostname,
				e.ReferrerPath, e.ReferrerDomain,
				source.path, source.domain,
				source.utmSource, source.utmMedium, source.utmCampaign, source.utmContent, source.utmTerm,
				source.gclid, source.fbclid, source.msclkid, source.ttclid, source.liFatID, source.twclid,
				source.aiProvider, source.aiChannel, source.aiDetection,
				e.UTMSource, e.UTMMedium, e.UTMCampaign, e.UTMContent, e.UTMTerm,
				e.Gclid, e.Fbclid, e.Msclkid, e.Ttclid, e.LiFatID, e.Twclid,
				e.EventName, e.Tag, props,
				e.LCP, e.INP, e.CLS, e.FCP, e.TTFB,
			)
		}

		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return fmt.Errorf("store: insert events: %w", err)
		}
	}
	return nil
}

// UpdateSessionIdentity stores the distinct ID and identify() properties on an
// existing session. Called by the collector on identify events.
func (s *Store) UpdateSessionIdentity(ctx context.Context, websiteID, sessionID, distinctID, props string) error {
	if props == "" {
		props = "{}"
	}
	_, err := s.w.ExecContext(ctx,
		`UPDATE session SET distinct_id = ?, props = ?
		 WHERE id = ? AND website_id = ?`,
		distinctID, props, sessionID, websiteID,
	)
	if err != nil {
		return fmt.Errorf("store: update session identity: %w", err)
	}
	return nil
}

// ListEvents returns the newest events of a website, newest first.
func (s *Store) ListEvents(ctx context.Context, websiteID string, limit, offset int) ([]Event, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := s.r.QueryContext(ctx,
		`SELECT id, website_id, session_id, visit_id, created_at, event_type, url_path,
		        url_query, page_title, hostname, referrer_path, referrer_domain,
		        utm_source, utm_medium, utm_campaign, utm_content, utm_term,
		        gclid, fbclid, msclkid, ttclid, li_fat_id, twclid,
		        event_name, tag, props, lcp, inp, cls, fcp, ttfb
		 FROM event
		 WHERE website_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ? OFFSET ?`,
		websiteID, limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list events: %w", err)
	}
	defer rows.Close()

	events := make([]Event, 0, limit)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list events: %w", err)
	}
	return events, nil
}

func scanEvent(rows *sql.Rows) (Event, error) {
	var e Event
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
		return Event{}, fmt.Errorf("store: scan event: %w", err)
	}
	e.LCP = nullFloat(&lcp)
	e.INP = nullFloat(&inp)
	e.CLS = nullFloat(&cls)
	e.FCP = nullFloat(&fcp)
	e.TTFB = nullFloat(&ttfb)
	return e, nil
}

func nullFloat(v *sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	return &f
}

func placeholders(rows, cols int) string {
	var b strings.Builder
	b.Grow(rows * cols * 2)
	for r := 0; r < rows; r++ {
		if r > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('(')
		for c := 0; c < cols; c++ {
			if c > 0 {
				b.WriteByte(',')
			}
			b.WriteByte('?')
		}
		b.WriteByte(')')
	}
	return b.String()
}
