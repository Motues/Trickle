package store

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/attribution"
)

// backfillAttribution derives entry UTM and AI markers for existing visits and
// events after migration 17. It runs once, guarded by the attribution_backfill
// marker row, and is idempotent if interrupted. Only values still present in
// the database are used: referrer/UTM columns and url_query when retained.
// Stripped historical queries never gain invented markers.
func (s *Store) backfillAttribution(ctx context.Context) error {
	var tables int
	if err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'attribution_backfill'`,
	).Scan(&tables); err != nil {
		return fmt.Errorf("store: check attribution backfill table: %w", err)
	}
	if tables == 0 {
		return nil
	}
	var done int
	if err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM attribution_backfill WHERE id = 1`,
	).Scan(&done); err != nil {
		return fmt.Errorf("store: check attribution backfill marker: %w", err)
	}
	if done > 0 {
		return nil
	}

	type eventRow struct {
		websiteID, visitID string
		createdAt, id      int64
		referrerDomain     string
		referrerPath       string
		utmSource          string
		utmMedium          string
		utmCampaign        string
		utmContent         string
		utmTerm            string
		urlQuery           string
	}
	type visitAgg struct {
		key     visitKey
		entry   eventRow
		entryAt int64
		ref     eventRow
		refAt   int64
		hasRef  bool
	}

	lastWebsite, lastVisit := "", ""
	const batchSize = 500
	for {
		type visitPair struct{ websiteID, visitID string }
		var pairs []visitPair
		rows, err := s.w.QueryContext(ctx,
			`SELECT DISTINCT website_id, visit_id FROM event
			 WHERE (website_id, visit_id) > (?, ?)
			 ORDER BY website_id, visit_id LIMIT ?`,
			lastWebsite, lastVisit, batchSize)
		if err != nil {
			return fmt.Errorf("store: backfill visit page: %w", err)
		}
		for rows.Next() {
			var pair visitPair
			if err := rows.Scan(&pair.websiteID, &pair.visitID); err != nil {
				rows.Close()
				return fmt.Errorf("store: scan backfill visit: %w", err)
			}
			pairs = append(pairs, pair)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("store: backfill visit rows: %w", err)
		}
		rows.Close()
		if len(pairs) == 0 {
			break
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
		request.WriteString(`) SELECT e.website_id, e.visit_id, e.created_at, e.id,
			e.referrer_domain, e.referrer_path,
			e.utm_source, e.utm_medium, e.utm_campaign, e.utm_content, e.utm_term, e.url_query
			FROM event e JOIN requested r
			  ON r.website_id = e.website_id AND r.visit_id = e.visit_id
			ORDER BY e.website_id, e.visit_id, e.created_at, e.id`)
		events, err := s.w.QueryContext(ctx, request.String(), args...)
		if err != nil {
			return fmt.Errorf("store: backfill events: %w", err)
		}
		aggs := make(map[visitKey]*visitAgg, len(pairs))
		order := make([]visitKey, 0, len(pairs))
		for events.Next() {
			var row eventRow
			if err := events.Scan(&row.websiteID, &row.visitID, &row.createdAt, &row.id,
				&row.referrerDomain, &row.referrerPath,
				&row.utmSource, &row.utmMedium, &row.utmCampaign, &row.utmContent, &row.utmTerm,
				&row.urlQuery); err != nil {
				events.Close()
				return fmt.Errorf("store: scan backfill event: %w", err)
			}
			key := visitKey{websiteID: row.websiteID, visitID: row.visitID}
			agg, ok := aggs[key]
			if !ok {
				agg = &visitAgg{key: key, entry: row, entryAt: row.createdAt, refAt: row.createdAt, ref: row}
				aggs[key] = agg
				order = append(order, key)
			} else if row.createdAt < agg.entryAt {
				agg.entry = row
				agg.entryAt = row.createdAt
			}
			if row.referrerDomain != "" && (!agg.hasRef || row.createdAt < agg.refAt) {
				agg.ref = row
				agg.refAt = row.createdAt
				agg.hasRef = true
			}
		}
		if err := events.Err(); err != nil {
			events.Close()
			return fmt.Errorf("store: backfill event rows: %w", err)
		}
		events.Close()

		for _, key := range order {
			if err := ctx.Err(); err != nil {
				return err
			}
			agg := aggs[key]
			entry := agg.entry
			ref := entry
			if agg.hasRef {
				ref = agg.ref
			}
			googSrc, oppRef := markersFromQuery(entry.urlQuery)
			result := attribution.Detect(ref.referrerDomain, entry.utmSource, entry.utmMedium, googSrc, oppRef)
			if _, err := s.w.ExecContext(ctx,
				`INSERT INTO visit_source
					(website_id, visit_id, referrer_domain, referrer_path, created_at,
					 utm_source, utm_medium, utm_campaign, utm_content, utm_term,
					 ai_provider, ai_channel, ai_detection)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT (website_id, visit_id) DO UPDATE SET
				   referrer_domain = CASE WHEN visit_source.referrer_domain <> '' THEN visit_source.referrer_domain ELSE excluded.referrer_domain END,
				   referrer_path = CASE WHEN visit_source.referrer_domain <> '' THEN visit_source.referrer_path ELSE excluded.referrer_path END,
				   utm_source = excluded.utm_source,
				   utm_medium = excluded.utm_medium,
				   utm_campaign = excluded.utm_campaign,
				   utm_content = excluded.utm_content,
				   utm_term = excluded.utm_term,
				   ai_provider = excluded.ai_provider,
				   ai_channel = excluded.ai_channel,
				   ai_detection = excluded.ai_detection`,
				key.websiteID, key.visitID, ref.referrerDomain, ref.referrerPath, ref.createdAt,
				entry.utmSource, entry.utmMedium, entry.utmCampaign, entry.utmContent, entry.utmTerm,
				result.Provider, result.Channel, result.Detection,
			); err != nil {
				return fmt.Errorf("store: backfill visit source: %w", err)
			}
		}
	}

	if _, err := s.w.ExecContext(ctx, `UPDATE event SET
		entry_utm_source = COALESCE((SELECT vs.utm_source FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		entry_utm_medium = COALESCE((SELECT vs.utm_medium FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		entry_utm_campaign = COALESCE((SELECT vs.utm_campaign FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		entry_utm_content = COALESCE((SELECT vs.utm_content FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		entry_utm_term = COALESCE((SELECT vs.utm_term FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		ai_provider = COALESCE((SELECT vs.ai_provider FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		ai_channel = COALESCE((SELECT vs.ai_channel FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), ''),
		ai_detection = COALESCE((SELECT vs.ai_detection FROM visit_source vs WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id), '')`); err != nil {
		return fmt.Errorf("store: backfill event attribution: %w", err)
	}

	if _, err := s.w.ExecContext(ctx,
		`INSERT INTO attribution_backfill (id, done_at) VALUES (1, ?)
		 ON CONFLICT (id) DO UPDATE SET done_at = excluded.done_at`,
		time.Now().Unix()); err != nil {
		return fmt.Errorf("store: mark attribution backfill: %w", err)
	}
	return nil
}

func markersFromQuery(raw string) (googSrc, oppRef string) {
	if raw == "" {
		return "", ""
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		// Still inspect pairs that parsed cleanly; malformed escapes must not
		// turn into a different marker.
		values = nil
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
			if values == nil {
				values = url.Values{}
			}
			values.Add(key, value)
		}
	}
	return values.Get("googsrc"), values.Get("oppref")
}
