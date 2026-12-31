package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ImportBatchResult reports how many imported events were new and how many
// duplicates were skipped because their source_key already existed.
type ImportBatchResult struct {
	EventsInserted int64
	EventsSkipped  int64
}

// ImportBatch upserts sessions and inserts imported events in one transaction.
// Events with a non-empty source_key that already exists for the website are
// skipped, so repeating an import never duplicates events. Sessions use the
// same attribute-filling upsert as the collector.
func (s *Store) ImportBatch(ctx context.Context, sessions []Session, events []Event) (ImportBatchResult, error) {
	if len(sessions) == 0 && len(events) == 0 {
		return ImportBatchResult{}, nil
	}
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return ImportBatchResult{}, fmt.Errorf("store: begin import batch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := nowUnix()
	if len(sessions) > 0 {
		if err := insertSessions(ctx, tx, dedupeSessions(sessions), now); err != nil {
			return ImportBatchResult{}, err
		}
	}
	var result ImportBatchResult
	if len(events) > 0 {
		sources, err := resolveVisitSources(ctx, tx, events, now)
		if err != nil {
			return ImportBatchResult{}, err
		}
		inserted, skipped, err := insertImportedEvents(ctx, tx, events, sources, now)
		if err != nil {
			return ImportBatchResult{}, err
		}
		result.EventsInserted = inserted
		result.EventsSkipped = skipped
	}
	if err := tx.Commit(); err != nil {
		return ImportBatchResult{}, fmt.Errorf("store: commit import batch: %w", err)
	}
	return result, nil
}

func insertImportedEvents(ctx context.Context, tx *sql.Tx, events []Event, sources []visitSource, now int64) (inserted, skipped int64, err error) {
	for start := 0; start < len(events); start += insertChunk {
		end := min(start+insertChunk, len(events))
		chunk := events[start:end]
		var b strings.Builder
		b.WriteString(`INSERT OR IGNORE INTO event
			(website_id, session_id, visit_id, created_at, event_type, url_path, url_query,
			 page_title, hostname, referrer_path, referrer_domain, entry_referrer_path,
			 entry_referrer_domain, entry_utm_source, entry_utm_medium, entry_utm_campaign,
			 entry_utm_content, entry_utm_term,
			 entry_gclid, entry_fbclid, entry_msclkid, entry_ttclid, entry_li_fat_id, entry_twclid,
			 ai_provider, ai_channel, ai_detection,
			 utm_source, utm_medium,
			 utm_campaign, utm_content, utm_term,
			 gclid, fbclid, msclkid, ttclid, li_fat_id, twclid,
			 event_name, tag, props, lcp, inp, cls, fcp, ttfb, source_key)
			VALUES `)
		b.WriteString(placeholders(len(chunk), eventColumns+1))
		args := make([]any, 0, len(chunk)*(eventColumns+1))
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
				e.LCP, e.INP, e.CLS, e.FCP, e.TTFB, e.SourceKey,
			)
		}
		res, execErr := tx.ExecContext(ctx, b.String(), args...)
		if execErr != nil {
			return inserted, skipped, fmt.Errorf("store: insert imported events: %w", execErr)
		}
		affected, rowsErr := res.RowsAffected()
		if rowsErr != nil {
			return inserted, skipped, fmt.Errorf("store: insert imported events: %w", rowsErr)
		}
		inserted += affected
		skipped += int64(len(chunk)) - affected
	}
	return inserted, skipped, nil
}

// ExistingEventSourceKeys returns which of the given source keys already exist
// for the website. It lets dry-run imports report duplicates without writing.
func (s *Store) ExistingEventSourceKeys(ctx context.Context, websiteID string, keys []string) (map[string]bool, error) {
	existing := make(map[string]bool)
	if websiteID == "" || len(keys) == 0 {
		return existing, nil
	}
	// Deduplicate and query in chunks to stay below SQLite's variable limit.
	unique := make([]string, 0, len(keys))
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, key)
	}
	const chunk = 500
	for start := 0; start < len(unique); start += chunk {
		end := min(start+chunk, len(unique))
		part := unique[start:end]
		args := make([]any, 0, len(part)+1)
		args = append(args, websiteID)
		for _, key := range part {
			args = append(args, key)
		}
		placeholders := strings.TrimRight(strings.Repeat("?,", len(part)), ",")
		rows, err := s.r.QueryContext(ctx,
			`SELECT source_key FROM event WHERE website_id = ? AND source_key IN (`+placeholders+`)`,
			args...)
		if err != nil {
			return nil, fmt.Errorf("store: existing event source keys: %w", err)
		}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: scan event source key: %w", err)
			}
			existing[key] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: existing event source keys: %w", err)
		}
		rows.Close()
	}
	return existing, nil
}

// GetImportCheckpoint returns the stored source hash and processed record
// index for a streaming import. A missing checkpoint returns ErrNotFound.
func (s *Store) GetImportCheckpoint(ctx context.Context, sourceKey string) (string, int64, error) {
	var (
		hash  string
		index int64
	)
	err := s.w.QueryRowContext(ctx,
		`SELECT source_hash, record_index FROM import_checkpoint WHERE source_key = ?`, sourceKey,
	).Scan(&hash, &index)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, fmt.Errorf("%w: import checkpoint %q", ErrNotFound, sourceKey)
		}
		return "", 0, fmt.Errorf("store: get import checkpoint: %w", err)
	}
	return hash, index, nil
}

// SaveImportCheckpoint records progress after a committed import batch.
func (s *Store) SaveImportCheckpoint(ctx context.Context, sourceKey, sourceHash string, recordIndex int64) error {
	_, err := s.w.ExecContext(ctx,
		`INSERT INTO import_checkpoint (source_key, source_hash, record_index, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (source_key) DO UPDATE SET
			source_hash = excluded.source_hash,
			record_index = excluded.record_index,
			updated_at = excluded.updated_at`,
		sourceKey, sourceHash, recordIndex, nowUnix(),
	)
	if err != nil {
		return fmt.Errorf("store: save import checkpoint: %w", err)
	}
	return nil
}

// DeleteImportCheckpoint removes a checkpoint, for example for -import-restart.
func (s *Store) DeleteImportCheckpoint(ctx context.Context, sourceKey string) error {
	_, err := s.w.ExecContext(ctx, `DELETE FROM import_checkpoint WHERE source_key = ?`, sourceKey)
	if err != nil {
		return fmt.Errorf("store: delete import checkpoint: %w", err)
	}
	return nil
}
