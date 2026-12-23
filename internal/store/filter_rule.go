package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Filter rule matchers and actions.
const (
	FilterRuleIP         = "ip"
	FilterRulePathPrefix = "path_prefix"
	FilterRuleCountry    = "country"
	FilterRuleUserAgent  = "user_agent"

	FilterActionExclude = "exclude"
	FilterActionInclude = "include"
)

// FilterRule excludes or includes matching traffic. A nil WebsiteID marks an
// explicitly global rule.
type FilterRule struct {
	ID        string  `json:"id"`
	WebsiteID *string `json:"websiteId"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Value     string  `json:"value"`
	Action    string  `json:"action"`
	Priority  int     `json:"priority"`
	Enabled   bool    `json:"enabled"`
	CreatedAt int64   `json:"createdAt"`
	UpdatedAt int64   `json:"updatedAt"`
}

// FilterRuleInput creates a rule. WebsiteID is empty for a global rule.
type FilterRuleInput struct {
	WebsiteID string
	Name      string
	Type      string
	Value     string
	Action    string
	Priority  int
	Enabled   *bool
}

// FilterRuleUpdate carries optional fields for a partial update.
type FilterRuleUpdate struct {
	Name     *string
	Type     *string
	Value    *string
	Action   *string
	Priority *int
	Enabled  *bool
}

func normalizeFilterRule(name, ruleType, value, action string) (string, string, string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", "", "", fmt.Errorf("%w: filter rule name is required", ErrInvalid)
	}
	if len(name) > 100 {
		return "", "", "", "", fmt.Errorf("%w: filter rule name is longer than 100 bytes", ErrInvalid)
	}
	ruleType = strings.ToLower(strings.TrimSpace(ruleType))
	value = strings.TrimSpace(value)
	switch ruleType {
	case FilterRuleIP:
		if value == "" {
			return "", "", "", "", fmt.Errorf("%w: IP rule needs an IP address or CIDR", ErrInvalid)
		}
		if strings.Contains(value, "/") {
			prefix, err := netip.ParsePrefix(value)
			if err != nil {
				return "", "", "", "", fmt.Errorf("%w: invalid IP/CIDR %q", ErrInvalid, value)
			}
			value = prefix.Masked().String()
		} else {
			addr, err := netip.ParseAddr(value)
			if err != nil {
				return "", "", "", "", fmt.Errorf("%w: invalid IP address %q", ErrInvalid, value)
			}
			value = netip.PrefixFrom(addr, addr.BitLen()).String()
		}
	case FilterRulePathPrefix:
		if value == "" || !strings.HasPrefix(value, "/") {
			return "", "", "", "", fmt.Errorf("%w: path prefix must start with /", ErrInvalid)
		}
		if len(value) > 500 {
			return "", "", "", "", fmt.Errorf("%w: path prefix is longer than 500 bytes", ErrInvalid)
		}
	case FilterRuleCountry:
		value = strings.ToUpper(value)
		if len(value) != 2 || value[0] < 'A' || value[0] > 'Z' || value[1] < 'A' || value[1] > 'Z' {
			return "", "", "", "", fmt.Errorf("%w: country must be a two-letter ISO code", ErrInvalid)
		}
	case FilterRuleUserAgent:
		if value == "" {
			return "", "", "", "", fmt.Errorf("%w: user agent rule needs a value", ErrInvalid)
		}
		if len(value) > 200 {
			return "", "", "", "", fmt.Errorf("%w: user agent value is longer than 200 bytes", ErrInvalid)
		}
	default:
		return "", "", "", "", fmt.Errorf("%w: unknown filter rule type %q", ErrInvalid, ruleType)
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		action = FilterActionExclude
	}
	if action != FilterActionExclude && action != FilterActionInclude {
		return "", "", "", "", fmt.Errorf("%w: action must be exclude or include", ErrInvalid)
	}
	return name, ruleType, value, action, nil
}

// NormalizeFilterRule validates and canonically formats a rule spec. It is used
// by the preview endpoint, which evaluates a draft rule without saving it.
func NormalizeFilterRule(name, ruleType, value, action string) (string, string, string, string, error) {
	return normalizeFilterRule(name, ruleType, value, action)
}

const filterRuleColumns = `id, website_id, name, type, value, action, priority, enabled, created_at, updated_at`

type filterRuleScanner interface {
	Scan(dest ...any) error
}

func scanFilterRule(row filterRuleScanner) (*FilterRule, error) {
	var (
		rule      FilterRule
		websiteID sql.NullString
		enabled   int
	)
	if err := row.Scan(&rule.ID, &websiteID, &rule.Name, &rule.Type, &rule.Value, &rule.Action,
		&rule.Priority, &enabled, &rule.CreatedAt, &rule.UpdatedAt); err != nil {
		return nil, err
	}
	if websiteID.Valid {
		id := websiteID.String
		rule.WebsiteID = &id
	}
	rule.Enabled = enabled != 0
	return &rule, nil
}

// ListEnabledFilterRulesForWebsite returns enabled site rules plus enabled
// global rules, ordered by priority descending, site-specific first on ties.
func (s *Store) ListEnabledFilterRulesForWebsite(ctx context.Context, websiteID string) ([]FilterRule, error) {
	rows, err := s.r.QueryContext(ctx,
		`SELECT `+filterRuleColumns+` FROM filter_rule
		 WHERE enabled = 1 AND (website_id = ? OR website_id IS NULL)
		 ORDER BY priority DESC, (website_id IS NULL), created_at ASC, id ASC`, websiteID)
	if err != nil {
		return nil, fmt.Errorf("store: list enabled filter rules: %w", err)
	}
	defer rows.Close()
	out := make([]FilterRule, 0, 8)
	for rows.Next() {
		rule, err := scanFilterRule(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan filter rule: %w", err)
		}
		out = append(out, *rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list enabled filter rules: %w", err)
	}
	return out, nil
}

// ListFilterRules returns rules for management. With a websiteID it returns
// that site's rules and global rules; with an empty websiteID it returns every
// rule.
func (s *Store) ListFilterRules(ctx context.Context, websiteID string) ([]FilterRule, error) {
	query := `SELECT ` + filterRuleColumns + ` FROM filter_rule`
	args := []any{}
	if websiteID != "" {
		query += ` WHERE website_id = ? OR website_id IS NULL`
		args = append(args, websiteID)
	}
	query += ` ORDER BY priority DESC, (website_id IS NULL), created_at ASC, id ASC`
	rows, err := s.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list filter rules: %w", err)
	}
	defer rows.Close()
	out := make([]FilterRule, 0, 8)
	for rows.Next() {
		rule, err := scanFilterRule(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan filter rule: %w", err)
		}
		out = append(out, *rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list filter rules: %w", err)
	}
	return out, nil
}

// GetFilterRule returns one rule by ID.
func (s *Store) GetFilterRule(ctx context.Context, id string) (*FilterRule, error) {
	return s.getFilterRule(ctx, s.r, id)
}

func (s *Store) getFilterRule(ctx context.Context, q rowQuerier, id string) (*FilterRule, error) {
	rule, err := scanFilterRule(q.QueryRowContext(ctx,
		`SELECT `+filterRuleColumns+` FROM filter_rule WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: filter rule %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get filter rule: %w", err)
	}
	return rule, nil
}

// CreateFilterRule validates and inserts a site or global rule.
func (s *Store) CreateFilterRule(ctx context.Context, in FilterRuleInput) (*FilterRule, error) {
	websiteID := strings.TrimSpace(in.WebsiteID)
	name, ruleType, value, action, err := normalizeFilterRule(in.Name, in.Type, in.Value, in.Action)
	if err != nil {
		return nil, err
	}
	if in.Priority < -10000 || in.Priority > 10000 {
		return nil, fmt.Errorf("%w: priority must be between -10000 and 10000", ErrInvalid)
	}
	if websiteID != "" {
		var exists int
		err := s.w.QueryRowContext(ctx,
			`SELECT 1 FROM website WHERE id = ? AND deleted_at IS NULL`, websiteID).Scan(&exists)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: website %s", ErrNotFound, websiteID)
			}
			return nil, fmt.Errorf("store: check website for filter rule: %w", err)
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := nowUnix()
	rule := &FilterRule{
		ID:        NewID(),
		Name:      name,
		Type:      ruleType,
		Value:     value,
		Action:    action,
		Priority:  in.Priority,
		Enabled:   enabled,
		CreatedAt: now,
		UpdatedAt: now,
	}
	var websiteArg any
	if websiteID != "" {
		id := websiteID
		rule.WebsiteID = &id
		websiteArg = websiteID
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	_, err = s.w.ExecContext(ctx,
		`INSERT INTO filter_rule (id, website_id, name, type, value, action, priority, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rule.ID, websiteArg, rule.Name, rule.Type, rule.Value, rule.Action, rule.Priority,
		enabledInt, rule.CreatedAt, rule.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("store: create filter rule: %w", err)
	}
	return rule, nil
}

// UpdateFilterRule applies the non-nil fields and returns the updated rule.
func (s *Store) UpdateFilterRule(ctx context.Context, id string, in FilterRuleUpdate) (*FilterRule, error) {
	rule, err := s.getFilterRule(ctx, s.w, id)
	if err != nil {
		return nil, err
	}
	name, ruleType, value, action := rule.Name, rule.Type, rule.Value, rule.Action
	if in.Name != nil {
		name = *in.Name
	}
	if in.Type != nil {
		ruleType = *in.Type
	}
	if in.Value != nil {
		value = *in.Value
	}
	if in.Action != nil {
		action = *in.Action
	}
	name, ruleType, value, action, err = normalizeFilterRule(name, ruleType, value, action)
	if err != nil {
		return nil, err
	}
	if in.Priority != nil {
		if *in.Priority < -10000 || *in.Priority > 10000 {
			return nil, fmt.Errorf("%w: priority must be between -10000 and 10000", ErrInvalid)
		}
		rule.Priority = *in.Priority
	}
	if in.Enabled != nil {
		rule.Enabled = *in.Enabled
	}
	if in.Name == nil && in.Type == nil && in.Value == nil && in.Action == nil && in.Priority == nil && in.Enabled == nil {
		return rule, nil
	}
	rule.Name, rule.Type, rule.Value, rule.Action = name, ruleType, value, action
	rule.UpdatedAt = nowUnix()
	enabledInt := 0
	if rule.Enabled {
		enabledInt = 1
	}
	_, err = s.w.ExecContext(ctx,
		`UPDATE filter_rule SET name = ?, type = ?, value = ?, action = ?, priority = ?, enabled = ?, updated_at = ?
		 WHERE id = ?`,
		rule.Name, rule.Type, rule.Value, rule.Action, rule.Priority, enabledInt, rule.UpdatedAt, id,
	)
	if err != nil {
		return nil, fmt.Errorf("store: update filter rule: %w", err)
	}
	return rule, nil
}

// DeleteFilterRule removes a rule.
func (s *Store) DeleteFilterRule(ctx context.Context, id string) error {
	res, err := s.w.ExecContext(ctx, `DELETE FROM filter_rule WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete filter rule: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete filter rule: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: filter rule %s", ErrNotFound, id)
	}
	return nil
}

// FilterRulePreview reports how many stored events in a range match a rule.
type FilterRulePreview struct {
	Supported bool   `json:"supported"`
	Matched   int64  `json:"matched"`
	Reason    string `json:"reason,omitempty"`
}

// PreviewFilterRule estimates historical matches for a draft rule. Raw IP
// addresses and user-agent strings are never stored, so those matchers can only
// be previewed live, not against history.
func (s *Store) PreviewFilterRule(ctx context.Context, websiteID string, rule FilterRule, startAt, endAt int64) (FilterRulePreview, error) {
	switch rule.Type {
	case FilterRulePathPrefix:
		pattern := escapeLike(rule.Value) + "%"
		var count int64
		err := s.r.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM event e WHERE e.website_id = ? AND e.created_at >= ? AND e.created_at < ?
			   AND e.url_path LIKE ? ESCAPE '\'`,
			websiteID, startAt, endAt, pattern).Scan(&count)
		if err != nil {
			return FilterRulePreview{}, fmt.Errorf("store: preview path filter: %w", err)
		}
		return FilterRulePreview{Supported: true, Matched: count}, nil
	case FilterRuleCountry:
		var count int64
		err := s.r.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM event e
			 JOIN session s ON s.id = e.session_id AND s.website_id = e.website_id
			 WHERE e.website_id = ? AND e.created_at >= ? AND e.created_at < ?
			   AND upper(s.country) = ?`,
			websiteID, startAt, endAt, strings.ToUpper(rule.Value)).Scan(&count)
		if err != nil {
			return FilterRulePreview{}, fmt.Errorf("store: preview country filter: %w", err)
		}
		return FilterRulePreview{Supported: true, Matched: count}, nil
	case FilterRuleIP:
		return FilterRulePreview{
			Supported: false,
			Reason:    "raw client IP addresses are not stored, so IP/CIDR rules cannot be previewed against historical events",
		}, nil
	case FilterRuleUserAgent:
		return FilterRulePreview{
			Supported: false,
			Reason:    "raw user-agent strings are not stored, so user-agent rules cannot be previewed against historical events",
		}, nil
	default:
		return FilterRulePreview{}, fmt.Errorf("%w: unknown filter rule type %q", ErrInvalid, rule.Type)
	}
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")
	return replacer.Replace(value)
}
