package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
)

type filterRuleResponse struct {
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

func filterRuleToResponse(rule *store.FilterRule) filterRuleResponse {
	return filterRuleResponse{
		ID:        rule.ID,
		WebsiteID: rule.WebsiteID,
		Name:      rule.Name,
		Type:      rule.Type,
		Value:     rule.Value,
		Action:    rule.Action,
		Priority:  rule.Priority,
		Enabled:   rule.Enabled,
		CreatedAt: rule.CreatedAt * 1000,
		UpdatedAt: rule.UpdatedAt * 1000,
	}
}

type filterRuleListResponse struct {
	Data []filterRuleResponse `json:"data"`
}

func (s *Server) handleListFilterRules(w http.ResponseWriter, r *http.Request) {
	websiteID := strings.TrimSpace(r.URL.Query().Get("websiteId"))
	if websiteID != "" {
		if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
			s.writeStoreError(w, err)
			return
		}
	}
	rules, err := s.st.ListFilterRules(r.Context(), websiteID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data := make([]filterRuleResponse, 0, len(rules))
	for i := range rules {
		data = append(data, filterRuleToResponse(&rules[i]))
	}
	writeJSON(w, http.StatusOK, filterRuleListResponse{Data: data})
}

type createFilterRuleRequest struct {
	WebsiteID string `json:"websiteId"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Value     string `json:"value"`
	Action    string `json:"action"`
	Priority  int    `json:"priority"`
	Enabled   *bool  `json:"enabled"`
}

func (s *Server) handleCreateFilterRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req createFilterRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	rule, err := s.st.CreateFilterRule(r.Context(), store.FilterRuleInput{
		WebsiteID: strings.TrimSpace(req.WebsiteID),
		Name:      req.Name,
		Type:      req.Type,
		Value:     req.Value,
		Action:    req.Action,
		Priority:  req.Priority,
		Enabled:   req.Enabled,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.col.InvalidateFilterRules()
	writeJSON(w, http.StatusCreated, filterRuleToResponse(rule))
}

type updateFilterRuleRequest struct {
	Name     *string `json:"name"`
	Type     *string `json:"type"`
	Value    *string `json:"value"`
	Action   *string `json:"action"`
	Priority *int    `json:"priority"`
	Enabled  *bool   `json:"enabled"`
}

func (s *Server) handleUpdateFilterRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req updateFilterRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == nil && req.Type == nil && req.Value == nil && req.Action == nil && req.Priority == nil && req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "no fields to update")
		return
	}
	rule, err := s.st.UpdateFilterRule(r.Context(), chi.URLParam(r, "ruleID"), store.FilterRuleUpdate{
		Name:     req.Name,
		Type:     req.Type,
		Value:    req.Value,
		Action:   req.Action,
		Priority: req.Priority,
		Enabled:  req.Enabled,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.col.InvalidateFilterRules()
	writeJSON(w, http.StatusOK, filterRuleToResponse(rule))
}

func (s *Server) handleDeleteFilterRule(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteFilterRule(r.Context(), chi.URLParam(r, "ruleID")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.col.InvalidateFilterRules()
	w.WriteHeader(http.StatusNoContent)
}

type previewFilterRuleRequest struct {
	WebsiteID string `json:"websiteId"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Value     string `json:"value"`
	Action    string `json:"action"`
	StartAt   int64  `json:"startAt"`
	EndAt     int64  `json:"endAt"`
}

type filterRulePreviewResponse struct {
	Supported bool   `json:"supported"`
	Matched   int64  `json:"matched"`
	Reason    string `json:"reason,omitempty"`
	StartAt   int64  `json:"startAt"`
	EndAt     int64  `json:"endAt"`
}

func (s *Server) handlePreviewFilterRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req previewFilterRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	websiteID := strings.TrimSpace(req.WebsiteID)
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "preview"
	}
	_, ruleType, value, action, err := store.NormalizeFilterRule(name, req.Type, req.Value, req.Action)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	endAt, hasEnd, err := parseMillisFromValue(req.EndAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "endAt must be unix milliseconds")
		return
	}
	startAt, hasStart, err := parseMillisFromValue(req.StartAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "startAt must be unix milliseconds")
		return
	}
	if !hasEnd {
		endAt = s.now().UnixMilli()
	}
	if !hasStart {
		startAt = endAt - int64(24*time.Hour/time.Millisecond)
	}
	if endAt <= startAt {
		writeError(w, http.StatusBadRequest, "endAt must be after startAt")
		return
	}
	preview, err := s.st.PreviewFilterRule(r.Context(), websiteID, store.FilterRule{
		Type: ruleType, Value: value, Action: action,
	}, startAt/1000, (endAt+999)/1000)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, filterRulePreviewResponse{
		Supported: preview.Supported,
		Matched:   preview.Matched,
		Reason:    preview.Reason,
		StartAt:   startAt,
		EndAt:     endAt,
	})
}

func parseMillisFromValue(value int64) (int64, bool, error) {
	if value <= 0 {
		return 0, false, nil
	}
	if value < 1_000_000_000_000 {
		value *= 1000
	}
	return value, true, nil
}
