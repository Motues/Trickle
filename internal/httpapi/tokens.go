package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
)

type apiTokenListResponse struct {
	Data []store.APIToken `json:"data"`
}

// apiTokenSecretResponse is returned only when a token is created or rotated.
// The plaintext Token field is not persisted anywhere and can never be fetched
// again; every other response uses store.APIToken without the secret.
type apiTokenSecretResponse struct {
	*store.APIToken
	Token string `json:"token"`
}

type createAPITokenRequest struct {
	Name      string `json:"name"`
	WebsiteID string `json:"websiteId"`
	// ExpiresAt is Unix seconds; omitted or null means the token never
	// expires. It must be in the future relative to the analytics clock.
	ExpiresAt *int64 `json:"expiresAt"`
}

const maxAPITokenBodyBytes = 16 << 10

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.st.ListAPITokens(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiTokenListResponse{Data: tokens})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAPITokenBodyBytes)
	var req createAPITokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if len(name) > 100 {
		writeError(w, http.StatusBadRequest, "name is longer than 100 characters")
		return
	}

	websiteID := strings.TrimSpace(req.WebsiteID)
	if websiteID != "" {
		if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "website not found")
				return
			}
			s.writeStoreError(w, err)
			return
		}
	}

	now := s.now().Unix()
	var expiresAt *int64
	if req.ExpiresAt != nil {
		if *req.ExpiresAt <= now {
			writeError(w, http.StatusBadRequest, "expiresAt must be in the future")
			return
		}
		value := *req.ExpiresAt
		expiresAt = &value
	}

	plaintext, prefix, hash, err := generateReadToken()
	if err != nil {
		s.log.Error("create api token: generate", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	token := store.APIToken{
		ID:          store.NewID(),
		Name:        name,
		TokenHash:   hash,
		TokenPrefix: prefix,
		WebsiteID:   websiteID,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
	}
	if err := s.st.CreateAPIToken(r.Context(), token); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "website not found")
		case errors.Is(err, store.ErrInvalid):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			s.log.Error("create api token", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
		}
		return
	}

	writeJSON(w, http.StatusCreated, apiTokenSecretResponse{APIToken: &token, Token: plaintext})
}

// handleRotateToken issues a new plaintext token for the same row. The old
// token stops working immediately because only the new hash is stored.
func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "tokenID")
	token, err := s.st.GetAPIToken(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if token.RevokedAt != nil {
		writeError(w, http.StatusConflict, "token is revoked")
		return
	}
	now := s.now().Unix()
	if token.ExpiresAt != nil && *token.ExpiresAt <= now {
		writeError(w, http.StatusConflict, "token is expired")
		return
	}

	plaintext, prefix, hash, err := generateReadToken()
	if err != nil {
		s.log.Error("rotate api token: generate", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	updated, err := s.st.RotateAPIToken(r.Context(), id, hash, prefix)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "not found")
		case errors.Is(err, store.ErrConflict):
			// Revoked concurrently between the read above and the update.
			writeError(w, http.StatusConflict, "token is revoked")
		case errors.Is(err, store.ErrInvalid):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			s.log.Error("rotate api token", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
		}
		return
	}

	writeJSON(w, http.StatusOK, apiTokenSecretResponse{APIToken: updated, Token: plaintext})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "tokenID")
	if err := s.st.RevokeAPIToken(r.Context(), id, s.now().Unix()); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
