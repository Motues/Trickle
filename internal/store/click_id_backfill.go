package store

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// clickIDValues holds the six ad click identifiers in canonical column order.
// They are always derived from the original page URL, never reconstructed
// from a stripped or allowlist-filtered query string.
type clickIDValues struct {
	gclid   string
	fbclid  string
	msclkid string
	ttclid  string
	liFatID string
	twclid  string
}

func (c clickIDValues) any() bool {
	return c.gclid != "" || c.fbclid != "" || c.msclkid != "" ||
		c.ttclid != "" || c.liFatID != "" || c.twclid != ""
}

// clickIDsFromQuery parses the six click identifiers from a stored query
// string. It mirrors the collector's parsing: the first value wins and values
// are truncated to 255 bytes on a UTF-8 boundary. Malformed percent-escapes
// are ignored pair by pair instead of inventing a different value.
func clickIDsFromQuery(raw string) clickIDValues {
	if raw == "" {
		return clickIDValues{}
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		values = make(url.Values)
		for _, part := range strings.Split(raw, "&") {
			key, value, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			key, errKey := url.QueryUnescape(key)
			value, errValue := url.QueryUnescape(value)
			if errKey != nil || errValue != nil {
				continue
			}
			values.Add(key, value)
		}
	}
	return clickIDValues{
		gclid:   truncateClickID(values.Get("gclid")),
		fbclid:  truncateClickID(values.Get("fbclid")),
		msclkid: truncateClickID(values.Get("msclkid")),
		ttclid:  truncateClickID(values.Get("ttclid")),
		liFatID: truncateClickID(values.Get("li_fat_id")),
		twclid:  truncateClickID(values.Get("twclid")),
	}
}

func truncateClickID(s string) string {
	const maxBytes = 255
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}

// backfillClickIDs derives ad click IDs for events collected before migration
// 19. It runs once after the attribution backfill, guarded by the
// click_id_backfill marker row, and is idempotent if interrupted. Only query
// strings still retained in event.url_query are inspected; click IDs that were
// stripped before storage are never invented. Existing non-empty values are
// never overwritten.
func (s *Store) backfillClickIDs(ctx context.Context) error {
	var tables int
	if err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'click_id_backfill'`,
	).Scan(&tables); err != nil {
		return fmt.Errorf("store: check click id backfill table: %w", err)
	}
	if tables == 0 {
		return nil
	}
	var done int
	if err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM click_id_backfill WHERE id = 1`,
	).Scan(&done); err != nil {
		return fmt.Errorf("store: check click id backfill marker: %w", err)
	}
	if done > 0 {
		return nil
	}

	if err := s.backfillRawClickIDs(ctx); err != nil {
		return err
	}
	if err := s.backfillEntryClickIDs(ctx); err != nil {
		return err
	}

	if _, err := s.w.ExecContext(ctx,
		`INSERT INTO click_id_backfill (id, done_at) VALUES (1, ?)
		 ON CONFLICT (id) DO UPDATE SET done_at = excluded.done_at`,
		time.Now().Unix()); err != nil {
		return fmt.Errorf("store: mark click id backfill: %w", err)
	}
	return nil
}

// backfillRawClickIDs fills event.gclid and friends from the retained
// url_query, but only where the raw column is still empty.
func (s *Store) backfillRawClickIDs(ctx context.Context) error {
	const batchSize = 500
	var lastID int64
	for {
		rows, err := s.w.QueryContext(ctx,
			`SELECT id, url_query FROM event
			 WHERE id > ? AND url_query <> ''
			   AND (gclid = '' OR fbclid = '' OR msclkid = '' OR ttclid = '' OR li_fat_id = '' OR twclid = '')
			 ORDER BY id LIMIT ?`,
			lastID, batchSize)
		if err != nil {
			return fmt.Errorf("store: backfill raw click ids page: %w", err)
		}
		type rawRow struct {
			id       int64
			urlQuery string
		}
		var batch []rawRow
		for rows.Next() {
			var row rawRow
			if err := rows.Scan(&row.id, &row.urlQuery); err != nil {
				rows.Close()
				return fmt.Errorf("store: scan backfill raw click ids: %w", err)
			}
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("store: backfill raw click id rows: %w", err)
		}
		rows.Close()
		if len(batch) == 0 {
			return nil
		}
		lastID = batch[len(batch)-1].id

		for _, row := range batch {
			ids := clickIDsFromQuery(row.urlQuery)
			if !ids.any() {
				continue
			}
			if _, err := s.w.ExecContext(ctx,
				`UPDATE event SET
				   gclid = CASE WHEN gclid = '' THEN ? ELSE gclid END,
				   fbclid = CASE WHEN fbclid = '' THEN ? ELSE fbclid END,
				   msclkid = CASE WHEN msclkid = '' THEN ? ELSE msclkid END,
				   ttclid = CASE WHEN ttclid = '' THEN ? ELSE ttclid END,
				   li_fat_id = CASE WHEN li_fat_id = '' THEN ? ELSE li_fat_id END,
				   twclid = CASE WHEN twclid = '' THEN ? ELSE twclid END
				 WHERE id = ?`,
				ids.gclid, ids.fbclid, ids.msclkid, ids.ttclid, ids.liFatID, ids.twclid, row.id,
			); err != nil {
				return fmt.Errorf("store: backfill raw click ids: %w", err)
			}
		}
	}
}

// backfillEntryClickIDs fills visit_source entry click IDs from each visit's
// earliest event and copies the resulting entry values onto event.entry_*.
// Existing non-empty visit_source or event.entry_* values win.
func (s *Store) backfillEntryClickIDs(ctx context.Context) error {
	type visitPair struct{ websiteID, visitID string }
	lastWebsite, lastVisit := "", ""
	const batchSize = 500
	for {
		var pairs []visitPair
		rows, err := s.w.QueryContext(ctx,
			`SELECT DISTINCT e.website_id, e.visit_id FROM event e
			 WHERE (e.website_id, e.visit_id) > (?, ?)
			   AND (e.gclid <> '' OR e.fbclid <> '' OR e.msclkid <> '' OR e.ttclid <> ''
			        OR e.li_fat_id <> '' OR e.twclid <> ''
			        OR EXISTS (
			            SELECT 1 FROM visit_source vs
			            WHERE vs.website_id = e.website_id AND vs.visit_id = e.visit_id
			              AND (vs.gclid <> '' OR vs.fbclid <> '' OR vs.msclkid <> '' OR vs.ttclid <> ''
			                   OR vs.li_fat_id <> '' OR vs.twclid <> '')))
			 ORDER BY e.website_id, e.visit_id LIMIT ?`,
			lastWebsite, lastVisit, batchSize)
		if err != nil {
			return fmt.Errorf("store: backfill click visit page: %w", err)
		}
		for rows.Next() {
			var pair visitPair
			if err := rows.Scan(&pair.websiteID, &pair.visitID); err != nil {
				rows.Close()
				return fmt.Errorf("store: scan backfill click visit: %w", err)
			}
			pairs = append(pairs, pair)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("store: backfill click visit rows: %w", err)
		}
		rows.Close()
		if len(pairs) == 0 {
			return nil
		}
		lastWebsite, lastVisit = pairs[len(pairs)-1].websiteID, pairs[len(pairs)-1].visitID

		var request strings.Builder
		request.WriteString(`WITH requested(website_id, visit_id) AS (VALUES `)
		args := make([]any, 0, len(pairs)*2)
		for i, pair := range pairs {
			if i > 0 {
				request.WriteByte(',')
			}
			request.WriteString(`(?, ?)`)
			args = append(args, pair.websiteID, pair.visitID)
		}
		request.WriteString(`) SELECT e.website_id, e.visit_id, e.created_at, e.gclid, e.fbclid,
			e.msclkid, e.ttclid, e.li_fat_id, e.twclid
			FROM event e JOIN requested r
			  ON r.website_id = e.website_id AND r.visit_id = e.visit_id
			ORDER BY e.website_id, e.visit_id, e.created_at, e.id`)
		events, err := s.w.QueryContext(ctx, request.String(), args...)
		if err != nil {
			return fmt.Errorf("store: backfill click events: %w", err)
		}
		type entryClick struct {
			createdAt int64
			ids       clickIDValues
		}
		entries := make(map[visitPair]entryClick, len(pairs))
		seen := make(map[visitPair]struct{}, len(pairs))
		for events.Next() {
			var (
				websiteID, visitID string
				createdAt          int64
				ids                clickIDValues
			)
			if err := events.Scan(&websiteID, &visitID, &createdAt,
				&ids.gclid, &ids.fbclid, &ids.msclkid, &ids.ttclid, &ids.liFatID, &ids.twclid); err != nil {
				events.Close()
				return fmt.Errorf("store: scan backfill click event: %w", err)
			}
			pair := visitPair{websiteID: websiteID, visitID: visitID}
			if _, ok := seen[pair]; ok {
				continue
			}
			seen[pair] = struct{}{}
			entries[pair] = entryClick{createdAt: createdAt, ids: ids}
		}
		if err := events.Err(); err != nil {
			events.Close()
			return fmt.Errorf("store: backfill click event rows: %w", err)
		}
		events.Close()

		for _, pair := range pairs {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry := entries[pair]
			if !entry.ids.any() {
				// Nothing to record for this visit; keep an existing row (which
				// may already carry entry click IDs) untouched.
				continue
			}
			if _, err := s.w.ExecContext(ctx,
				`INSERT INTO visit_source
				   (website_id, visit_id, created_at, gclid, fbclid, msclkid, ttclid, li_fat_id, twclid)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT (website_id, visit_id) DO UPDATE SET
				   gclid = CASE WHEN visit_source.gclid <> '' THEN visit_source.gclid ELSE excluded.gclid END,
				   fbclid = CASE WHEN visit_source.fbclid <> '' THEN visit_source.fbclid ELSE excluded.fbclid END,
				   msclkid = CASE WHEN visit_source.msclkid <> '' THEN visit_source.msclkid ELSE excluded.msclkid END,
				   ttclid = CASE WHEN visit_source.ttclid <> '' THEN visit_source.ttclid ELSE excluded.ttclid END,
				   li_fat_id = CASE WHEN visit_source.li_fat_id <> '' THEN visit_source.li_fat_id ELSE excluded.li_fat_id END,
				   twclid = CASE WHEN visit_source.twclid <> '' THEN visit_source.twclid ELSE excluded.twclid END`,
				pair.websiteID, pair.visitID, entry.createdAt,
				entry.ids.gclid, entry.ids.fbclid, entry.ids.msclkid, entry.ids.ttclid, entry.ids.liFatID, entry.ids.twclid,
			); err != nil {
				return fmt.Errorf("store: backfill click visit source: %w", err)
			}
		}

		var update strings.Builder
		update.WriteString(`UPDATE event SET
			entry_gclid = CASE WHEN entry_gclid <> '' THEN entry_gclid ELSE COALESCE((SELECT vs.gclid FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '') END,
			entry_fbclid = CASE WHEN entry_fbclid <> '' THEN entry_fbclid ELSE COALESCE((SELECT vs.fbclid FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '') END,
			entry_msclkid = CASE WHEN entry_msclkid <> '' THEN entry_msclkid ELSE COALESCE((SELECT vs.msclkid FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '') END,
			entry_ttclid = CASE WHEN entry_ttclid <> '' THEN entry_ttclid ELSE COALESCE((SELECT vs.ttclid FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '') END,
			entry_li_fat_id = CASE WHEN entry_li_fat_id <> '' THEN entry_li_fat_id ELSE COALESCE((SELECT vs.li_fat_id FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '') END,
			entry_twclid = CASE WHEN entry_twclid <> '' THEN entry_twclid ELSE COALESCE((SELECT vs.twclid FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '') END
			WHERE (website_id, visit_id) IN (VALUES `)
		updateArgs := make([]any, 0, len(pairs)*2)
		for i, pair := range pairs {
			if i > 0 {
				update.WriteByte(',')
			}
			update.WriteString(`(?, ?)`)
			updateArgs = append(updateArgs, pair.websiteID, pair.visitID)
		}
		update.WriteByte(')')
		if _, err := s.w.ExecContext(ctx, update.String(), updateArgs...); err != nil {
			return fmt.Errorf("store: backfill click event entry: %w", err)
		}
	}
}
