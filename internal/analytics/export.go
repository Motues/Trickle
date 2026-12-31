package analytics

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Motues/trickle/internal/store"
)

// ExportQuery is the parameter set for CSV export.
type ExportQuery struct {
	Type  string // all (default), pageview, custom, performance
	Event string
}

// ExportPlan is a validated and prepared export. PrepareExport performs every
// query validation and opens the cursor before the HTTP layer writes response
// headers, so an invalid range/filter/type cannot become "200 + empty CSV".
type ExportPlan struct {
	rows *sql.Rows
	loc  *time.Location
}

// PrepareExport validates q and eq and executes the export query. Callers must
// either call Stream or Close to release the cursor.
func (s *Service) PrepareExport(ctx context.Context, q Query, eq ExportQuery) (*ExportPlan, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}

	w, _, err := q.baseWhere()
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
	if search, args := eventSearchClause(q.Search); search != "" {
		w.add(search, args...)
	}

	query := `SELECT e.created_at, e.url_path, e.url_query, e.page_title,
		` + attributedReferrerDomainSQL + ` AS referrer_domain,
			s.country, s.region, s.city, s.browser, s.os, s.device, s.screen, s.language,
			e.event_type, e.event_name, e.tag, e.session_id, e.visit_id, e.props,
			e.gclid, e.fbclid, e.msclkid, e.ttclid, e.li_fat_id, e.twclid
		FROM event e
		JOIN session s ON s.id = e.session_id AND s.website_id = e.website_id
		WHERE ` + w.sql() + `
		ORDER BY e.created_at ASC, e.id ASC`

	rows, err := s.st.Reader().QueryContext(ctx, query, w.args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: export: %w", err)
	}
	return &ExportPlan{rows: rows, loc: q.Loc}, nil
}

// Close releases the underlying cursor. It is safe to call more than once.
func (p *ExportPlan) Close() {
	if p != nil && p.rows != nil {
		_ = p.rows.Close()
	}
}

// Stream streams the prepared export as CSV, including the UTF-8 BOM.
func (p *ExportPlan) Stream(dst io.Writer) error {
	defer p.Close()
	rows := p.rows

	// UTF-8 BOM so Excel on Windows does not mangle Chinese values.
	if _, err := dst.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return fmt.Errorf("analytics: export: %w", err)
	}

	buffered := bufio.NewWriter(dst)
	cw := csv.NewWriter(buffered)

	header := []string{
		"created_at", "date", "url_path", "url_query", "page_title", "referrer_domain",
		"country", "region", "city", "browser", "os", "device", "screen", "language",
		"event_type", "event_name", "tag", "session_id", "visit_id", "props",
		"gclid", "fbclid", "msclkid", "ttclid", "li_fat_id", "twclid",
	}
	if err := cw.Write(header); err != nil {
		return fmt.Errorf("analytics: export header: %w", err)
	}

	record := make([]string, len(header))
	for rows.Next() {
		var (
			createdAt                                    int64
			eventType                                    int
			urlPath, urlQuery, pageTitle, referrerDomain string
			country, region, city, browser, osName       string
			device, screen, language                     string
			eventName, tag, sessionID, visitID, props    string
			gclid, fbclid, msclkid, ttclid, liFatID      string
			twclid                                       string
		)
		if err := rows.Scan(
			&createdAt, &urlPath, &urlQuery, &pageTitle, &referrerDomain,
			&country, &region, &city, &browser, &osName, &device, &screen, &language,
			&eventType, &eventName, &tag, &sessionID, &visitID, &props,
			&gclid, &fbclid, &msclkid, &ttclid, &liFatID, &twclid,
		); err != nil {
			return fmt.Errorf("analytics: scan export: %w", err)
		}

		record[0] = fmt.Sprintf("%d", createdAt)
		record[1] = time.Unix(createdAt, 0).In(p.loc).Format(time.RFC3339)
		record[2] = csvSafe(urlPath)
		record[3] = csvSafe(urlQuery)
		record[4] = csvSafe(pageTitle)
		record[5] = csvSafe(referrerDomain)
		record[6] = csvSafe(country)
		record[7] = csvSafe(region)
		record[8] = csvSafe(city)
		record[9] = csvSafe(browser)
		record[10] = csvSafe(osName)
		record[11] = csvSafe(device)
		record[12] = csvSafe(screen)
		record[13] = csvSafe(language)
		record[14] = eventTypeName(eventType)
		record[15] = csvSafe(eventName)
		record[16] = csvSafe(tag)
		record[17] = csvSafe(sessionID)
		record[18] = csvSafe(visitID)
		record[19] = csvSafe(props)
		record[20] = csvSafe(gclid)
		record[21] = csvSafe(fbclid)
		record[22] = csvSafe(msclkid)
		record[23] = csvSafe(ttclid)
		record[24] = csvSafe(liFatID)
		record[25] = csvSafe(twclid)

		if err := cw.Write(record); err != nil {
			return fmt.Errorf("analytics: export row: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("analytics: export: %w", err)
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("analytics: export flush: %w", err)
	}
	if err := buffered.Flush(); err != nil {
		return fmt.Errorf("analytics: export flush: %w", err)
	}
	return nil
}

// Export streams the event log as CSV. It intentionally has no row cap; the
// caller's time range and filters bound the work.
func (s *Service) Export(ctx context.Context, q Query, eq ExportQuery, dst io.Writer) error {
	plan, err := s.PrepareExport(ctx, q, eq)
	if err != nil {
		return err
	}
	return plan.Stream(dst)
}

// csvSafe neutralises spreadsheet formula injection. Analytics values such as
// page titles, paths, UTM parameters and custom properties are controlled by
// the tracked site (or whoever can post events), and a cell starting with one
// of these characters is evaluated as a formula by Excel, LibreOffice and
// Google Sheets. A leading apostrophe keeps the text literal.
func csvSafe(value string) string {
	if value == "" {
		return value
	}
	// A leading tab, carriage return or line feed is itself a known formula
	// injection prefix in spreadsheet importers, even without =/+/-/@ after it.
	if value[0] == '\t' || value[0] == '\r' || value[0] == '\n' {
		return "'" + value
	}
	// Spreadsheets may ignore leading whitespace, zero-width characters and a
	// BOM before deciding that a cell is a formula. Inspect the first visible
	// rune while keeping the original text (readability) if it is suspicious.
	trimmed := strings.TrimLeftFunc(value, isLeadingCSVNoise)
	if trimmed == "" {
		return value
	}
	first, _ := utf8.DecodeRuneInString(trimmed)
	switch first {
	case '=', '+', '@':
		return "'" + value
	case '-':
		// Ordinary negative numbers are data, not formulas; keep them numeric.
		if isPlainNegativeNumber(trimmed) {
			return value
		}
		return "'" + value
	default:
		return value
	}
}

func isLeadingCSVNoise(r rune) bool {
	return unicode.IsSpace(r) || r == '\uFEFF' || r == '\u200B' || r == '\u200C' || r == '\u200D'
}

// isPlainNegativeNumber accepts -12, -3.5 and -1e-3 but rejects anything that
// could carry a formula after the minus sign (such as -1+1 or --cmd).
func isPlainNegativeNumber(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	rest := s[1:]
	i, digits := 0, 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
		digits++
	}
	if i < len(rest) && rest[i] == '.' {
		i++
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(rest) && (rest[i] == 'e' || rest[i] == 'E') {
		i++
		if i < len(rest) && (rest[i] == '+' || rest[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(rest)
}

func eventTypeName(eventType int) string {
	switch eventType {
	case store.EventTypePageView:
		return "pageview"
	case store.EventTypeCustom:
		return "custom"
	case store.EventTypeLink:
		return "link"
	case store.EventTypePixel:
		return "pixel"
	case store.EventTypePerformance:
		return "performance"
	default:
		return "other"
	}
}
