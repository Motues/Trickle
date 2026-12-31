package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/Motues/trickle/internal/attribution"
)

// visitKey identifies the attribution bucket: a visit belongs to one website.
type visitKey struct {
	websiteID string
	visitID   string
}

// visitSource is the entry attribution recorded once per visit: the first
// external referrer plus the entry UTM values and derived AI markers.
type visitSource struct {
	domain      string
	path        string
	utmSource   string
	utmMedium   string
	utmCampaign string
	utmContent  string
	utmTerm     string
	aiProvider  string
	aiChannel   string
	aiDetection string
	gclid       string
	fbclid      string
	msclkid     string
	ttclid      string
	liFatID     string
	twclid      string
}

func eventAt(e Event, fallback int64) int64 {
	if e.CreatedAt != 0 {
		return e.CreatedAt
	}
	return fallback
}

// resolveVisitSources records the first external referrer and the entry
// attribution of each visit, and returns the attributed source for every event
// in the batch. The entry UTM values and derived AI markers come from the
// earliest event of the visit; the referrer keeps the historical rule (earliest
// event that carries an external referrer). AI detection reads the raw
// googsrc/oppref markers from Event.GoogSrc/Event.OppRef, which the collector
// derives from the original URL without storing the query string.
func resolveVisitSources(ctx context.Context, tx *sql.Tx, events []Event, now int64) ([]visitSource, error) {
	out := make([]visitSource, len(events))
	if len(events) == 0 {
		return out, nil
	}

	type visitAgg struct {
		key     visitKey
		entry   int
		ref     int
		entryAt int64
		refAt   int64
	}
	aggs := make(map[visitKey]*visitAgg, len(events))
	order := make([]visitKey, 0, len(events))
	for i := range events {
		e := &events[i]
		key := visitKey{websiteID: e.WebsiteID, visitID: e.VisitID}
		at := eventAt(*e, now)
		agg, ok := aggs[key]
		if !ok {
			agg = &visitAgg{key: key, entry: i, ref: -1, entryAt: at, refAt: at}
			aggs[key] = agg
			order = append(order, key)
		} else if at < agg.entryAt {
			agg.entry = i
			agg.entryAt = at
		}
		if e.ReferrerDomain != "" {
			if agg.ref == -1 || at < agg.refAt {
				agg.ref = i
				agg.refAt = at
			}
		}
	}

	type candidate struct {
		key       visitKey
		createdAt int64
		source    visitSource
	}
	candidates := make([]candidate, 0, len(order))
	for _, key := range order {
		agg := aggs[key]
		entry := events[agg.entry]
		ref := entry
		if agg.ref >= 0 {
			ref = events[agg.ref]
		}
		result := attribution.Detect(ref.ReferrerDomain, entry.UTMSource, entry.UTMMedium, entry.GoogSrc, entry.OppRef)
		candidates = append(candidates, candidate{
			key:       key,
			createdAt: eventAt(ref, now),
			source: visitSource{
				domain:      ref.ReferrerDomain,
				path:        ref.ReferrerPath,
				utmSource:   entry.UTMSource,
				utmMedium:   entry.UTMMedium,
				utmCampaign: entry.UTMCampaign,
				utmContent:  entry.UTMContent,
				utmTerm:     entry.UTMTerm,
				aiProvider:  result.Provider,
				aiChannel:   result.Channel,
				aiDetection: result.Detection,
				gclid:       entry.Gclid,
				fbclid:      entry.Fbclid,
				msclkid:     entry.Msclkid,
				ttclid:      entry.Ttclid,
				liFatID:     entry.LiFatID,
				twclid:      entry.Twclid,
			},
		})
	}

	const visitSourceColumns = 19
	for start := 0; start < len(candidates); start += insertChunk {
		end := min(start+insertChunk, len(candidates))
		chunk := candidates[start:end]
		var b strings.Builder
		b.WriteString(`INSERT INTO visit_source
			(website_id, visit_id, referrer_domain, referrer_path, created_at,
			 utm_source, utm_medium, utm_campaign, utm_content, utm_term,
			 ai_provider, ai_channel, ai_detection,
			 gclid, fbclid, msclkid, ttclid, li_fat_id, twclid) VALUES `)
		b.WriteString(placeholders(len(chunk), visitSourceColumns))
		b.WriteString(` ON CONFLICT (website_id, visit_id) DO NOTHING`)
		args := make([]any, 0, len(chunk)*visitSourceColumns)
		for _, c := range chunk {
			s := c.source
			args = append(args, c.key.websiteID, c.key.visitID, s.domain, s.path, c.createdAt,
				s.utmSource, s.utmMedium, s.utmCampaign, s.utmContent, s.utmTerm,
				s.aiProvider, s.aiChannel, s.aiDetection,
				s.gclid, s.fbclid, s.msclkid, s.ttclid, s.liFatID, s.twclid)
		}
		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return nil, fmt.Errorf("store: insert visit sources: %w", err)
		}
	}

	sources := make(map[visitKey]visitSource, len(order))
	const keyChunk = 400
	for start := 0; start < len(order); start += keyChunk {
		end := min(start+keyChunk, len(order))
		chunk := order[start:end]
		var b strings.Builder
		b.WriteString(`WITH requested(website_id, visit_id) AS (VALUES `)
		for i := range chunk {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`(?, ?)`)
		}
		b.WriteString(`) SELECT vs.website_id, vs.visit_id,
			       vs.referrer_domain, vs.referrer_path,
			       vs.utm_source, vs.utm_medium, vs.utm_campaign, vs.utm_content, vs.utm_term,
			       vs.ai_provider, vs.ai_channel, vs.ai_detection,
			       vs.gclid, vs.fbclid, vs.msclkid, vs.ttclid, vs.li_fat_id, vs.twclid
			FROM visit_source vs
			JOIN requested r ON r.website_id = vs.website_id AND r.visit_id = vs.visit_id`)
		args := make([]any, 0, len(chunk)*2)
		for _, key := range chunk {
			args = append(args, key.websiteID, key.visitID)
		}
		rows, err := tx.QueryContext(ctx, b.String(), args...)
		if err != nil {
			return nil, fmt.Errorf("store: load visit sources: %w", err)
		}
		for rows.Next() {
			var websiteID, visitID string
			var source visitSource
			if err := rows.Scan(&websiteID, &visitID,
				&source.domain, &source.path,
				&source.utmSource, &source.utmMedium, &source.utmCampaign, &source.utmContent, &source.utmTerm,
				&source.aiProvider, &source.aiChannel, &source.aiDetection,
				&source.gclid, &source.fbclid, &source.msclkid, &source.ttclid, &source.liFatID, &source.twclid); err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: scan visit source: %w", err)
			}
			sources[visitKey{websiteID: websiteID, visitID: visitID}] = source
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: visit source rows: %w", err)
		}
		rows.Close()
	}

	for i, e := range events {
		if source, ok := sources[visitKey{websiteID: e.WebsiteID, visitID: e.VisitID}]; ok {
			out[i] = source
		}
	}
	return out, nil
}
