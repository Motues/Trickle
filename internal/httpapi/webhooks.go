package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
	"github.com/Motues/trickle/internal/webhook"
)

type webhookResponse struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	URL                string   `json:"url"`
	Events             []string `json:"events"`
	Enabled            bool     `json:"enabled"`
	MaxRetries         int      `json:"maxRetries"`
	TimeoutSeconds     int      `json:"timeoutSeconds"`
	HasSecret          bool     `json:"hasSecret"`
	LastDeliveryAt     *int64   `json:"lastDeliveryAt"`
	LastDeliveryStatus *int     `json:"lastDeliveryStatus"`
	LastDeliveryError  string   `json:"lastDeliveryError"`
	CreatedAt          int64    `json:"createdAt"`
	UpdatedAt          int64    `json:"updatedAt"`
}

type webhookSecretResponse struct {
	webhookResponse
	Secret string `json:"secret"`
}

func webhookToResponse(hook *store.Webhook) webhookResponse {
	events := hook.Events
	if events == nil {
		events = []string{}
	}
	var lastAt *int64
	if hook.LastDeliveryAt != nil {
		ms := *hook.LastDeliveryAt * 1000
		lastAt = &ms
	}
	return webhookResponse{
		ID:                 hook.ID,
		Name:               hook.Name,
		URL:                hook.URL,
		Events:             append([]string{}, events...),
		Enabled:            hook.Enabled,
		MaxRetries:         hook.MaxRetries,
		TimeoutSeconds:     hook.TimeoutSeconds,
		HasSecret:          hook.Secret != "",
		LastDeliveryAt:     lastAt,
		LastDeliveryStatus: hook.LastDeliveryCode,
		LastDeliveryError:  hook.LastDeliveryErr,
		CreatedAt:          hook.CreatedAt * 1000,
		UpdatedAt:          hook.UpdatedAt * 1000,
	}
}

type webhookListResponse struct {
	Data []webhookResponse `json:"data"`
}

func (s *Server) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	hooks, err := s.st.ListWebhooks(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data := make([]webhookResponse, 0, len(hooks))
	for i := range hooks {
		data = append(data, webhookToResponse(&hooks[i]))
	}
	writeJSON(w, http.StatusOK, webhookListResponse{Data: data})
}

func validateWebhookEvents(events []string) ([]string, error) {
	if len(events) == 0 {
		return nil, errors.New("at least one webhook event is required")
	}
	out := make([]string, 0, len(events))
	seen := make(map[string]struct{}, len(events))
	for _, event := range events {
		event = strings.TrimSpace(event)
		if !webhook.ValidEvent(event) {
			return nil, errors.New("unknown webhook event: " + event)
		}
		if _, dup := seen[event]; dup {
			continue
		}
		seen[event] = struct{}{}
		out = append(out, event)
	}
	return out, nil
}

type createWebhookRequest struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	Secret         string   `json:"secret"`
	Events         []string `json:"events"`
	Enabled        *bool    `json:"enabled"`
	MaxRetries     *int     `json:"maxRetries"`
	TimeoutSeconds *int     `json:"timeoutSeconds"`
}

func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req createWebhookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	events, err := validateWebhookEvents(req.Events)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	secret := strings.TrimSpace(req.Secret)
	if secret == "" {
		secret, err = webhook.GenerateSecret()
		if err != nil {
			s.log.Error("create webhook: generate secret", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
	}
	hook, err := s.st.CreateWebhook(r.Context(), store.WebhookInput{
		Name:           req.Name,
		URL:            req.URL,
		Secret:         secret,
		Events:         events,
		Enabled:        req.Enabled,
		MaxRetries:     req.MaxRetries,
		TimeoutSeconds: req.TimeoutSeconds,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, webhookSecretResponse{
		webhookResponse: webhookToResponse(hook),
		Secret:          hook.Secret,
	})
}

type updateWebhookRequest struct {
	Name           *string   `json:"name"`
	URL            *string   `json:"url"`
	Events         *[]string `json:"events"`
	Enabled        *bool     `json:"enabled"`
	MaxRetries     *int      `json:"maxRetries"`
	TimeoutSeconds *int      `json:"timeoutSeconds"`
}

func (s *Server) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req updateWebhookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Name == nil && req.URL == nil && req.Events == nil && req.Enabled == nil && req.MaxRetries == nil && req.TimeoutSeconds == nil {
		writeError(w, http.StatusBadRequest, "no fields to update")
		return
	}
	var events *[]string
	if req.Events != nil {
		clean, err := validateWebhookEvents(*req.Events)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		events = &clean
	}
	hook, err := s.st.UpdateWebhook(r.Context(), chi.URLParam(r, "webhookID"), store.WebhookUpdate{
		Name:           req.Name,
		URL:            req.URL,
		Events:         events,
		Enabled:        req.Enabled,
		MaxRetries:     req.MaxRetries,
		TimeoutSeconds: req.TimeoutSeconds,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, webhookToResponse(hook))
}

func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteWebhook(r.Context(), chi.URLParam(r, "webhookID")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	secret, err := webhook.GenerateSecret()
	if err != nil {
		s.log.Error("rotate webhook secret", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	hook, err := s.st.RotateWebhookSecret(r.Context(), chi.URLParam(r, "webhookID"), secret)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, webhookSecretResponse{
		webhookResponse: webhookToResponse(hook),
		Secret:          hook.Secret,
	})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	hook, err := s.st.GetWebhook(r.Context(), chi.URLParam(r, "webhookID"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if s.webhooks == nil {
		writeError(w, http.StatusServiceUnavailable, "webhook delivery is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result := s.webhooks.Test(ctx, hook)
	writeJSON(w, http.StatusOK, result)
}
