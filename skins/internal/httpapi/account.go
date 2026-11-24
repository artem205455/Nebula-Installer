package httpapi

// The caller's own account of docs/CONTRACT-SKINS.md §6.5: who the token
// belongs to, a new pair, and a logout.

import (
	"errors"
	"net/http"

	"github.com/nebula-client/installer/skins/internal/store"
)

// meResponse is the body of GET /v1/me (§6.5).
type meResponse struct {
	User   profileJSON `json:"user"`
	Tokens tokenState  `json:"tokens"`
}

// tokenState is what GET /v1/me says about the token that proved the request.
type tokenState struct {
	ExpiresAt string `json:"expiresAt"`
}

// refreshRequest is the body of POST /v1/tokens/refresh (§6.5).
type refreshRequest struct {
	Refresh string `json:"refresh"`
}

// handleMe answers GET /v1/me with the caller's profile and the life of the
// token that proved it.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, meResponse{
		User:   s.profile(r.Context(), auth.User),
		Tokens: tokenState{ExpiresAt: formatTime(auth.ExpiresAt)},
	})
}

// handleRefresh rotates a refresh token (§7). A token that was already used is
// a 401 with refresh_reused, and its whole family is revoked by the store.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	if !s.allow(w, "auth:"+clientIP(r), ruleAuth, 1) {
		return
	}
	var request refreshRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return
	}

	session, err := s.db.Refresh(r.Context(), request.Refresh)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrRefreshReused):
			writeError(w, http.StatusUnauthorized, "refresh_reused",
				"this refresh token was already used; the family is revoked")
		case errors.Is(err, store.ErrUnauthorized):
			writeUnauthorized(w)
		default:
			s.fail(w, r, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, tokensJSON{
		Access:    session.Access,
		Refresh:   session.Refresh,
		ExpiresIn: secondsUntil(session.ExpiresAt, s.now()),
	})
}

// handleLogout revokes the access token and its family (§6.5, §7), and answers
// 204 with no body.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	raw, ok := bearerToken(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	if err := s.db.Logout(r.Context(), raw); err != nil {
		if errors.Is(err, store.ErrUnauthorized) {
			writeUnauthorized(w)
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
