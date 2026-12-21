package httpapi

// The linking lifecycle of docs/CONTRACT-SKINS.md §6.2 and §6.3.
//
// The launcher starts an attempt and polls it with a state; the site confirms
// the code it was given, and only after its own session proved a Minecraft
// UUID. The state and the code reach the store as digests, the attempt is
// consumed once, and the token pair is returned in exactly one answer.

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/siteauth"
	"github.com/nebula-client/installer/skins/internal/store"
)

const (
	// maxLinkBody is the largest body of the linking endpoints.
	maxLinkBody = 4 << 10
	// siteSessionCookie is the cookie §5 names for the site's session.
	siteSessionCookie = "nebula_site"
	// maxReturnURL is the length of a return address (§3, a VARCHAR(255)).
	maxReturnURL = 255
	// maxState is the longest state this API accepts: 32 bytes in base64url
	// is 43 characters, and the rest is room for what a launcher may append.
	maxState = 128
)

// namePattern is what §9.5 allows for a name: 1 to 16 characters, stored and
// rendered as text, never as a key and never as a path.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

// linkStartRequest is the body of POST /v1/link/start (§6.2).
type linkStartRequest struct {
	MinecraftUUID string `json:"minecraftUuid"`
	Name          string `json:"name"`
	Return        string `json:"return"`
}

// linkStartResponse is the answer of POST /v1/link/start.
type linkStartResponse struct {
	State     string `json:"state"`
	Code      string `json:"code"`
	URL       string `json:"url"`
	ExpiresIn int    `json:"expiresIn"`
}

// linkPollResponse is the answer of GET /v1/link/{state} (§6.3), and the 410 it
// answers when the attempt is over.
type linkPollResponse struct {
	Status string       `json:"status"`
	User   *profileJSON `json:"user,omitempty"`
	Tokens *tokensJSON  `json:"tokens,omitempty"`
}

// linkConfirmRequest is the body of POST /v1/link/confirm (§6.3).
type linkConfirmRequest struct {
	Code string `json:"code"`
}

// linkConfirmResponse is the answer of POST /v1/link/confirm.
type linkConfirmResponse struct {
	Linked        bool   `json:"linked"`
	MinecraftUUID string `json:"minecraftUuid"`
	NebulaUUID    string `json:"nebulaUuid"`
}

// handleLinkStart creates one linking attempt (§6.2).
func (s *Server) handleLinkStart(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	if !s.allow(w, "auth:"+s.ip(r), ruleAuth, 1) {
		return
	}

	var request linkStartRequest
	if !decodeJSON(w, r, maxLinkBody, &request) {
		return
	}
	minecraft, err := id.ParseUUID(request.MinecraftUUID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "minecraftUuid is not a UUID")
		return
	}
	name := strings.TrimSpace(request.Name)
	if !namePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"name must be 1 to 16 characters of A-Z, a-z, 0-9 or _")
		return
	}
	returnURL, ok := validReturnURL(request.Return)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"return must be the launcher's own loopback address: localhost, 127.0.0.0/8 or ::1, "+
				"with a port it listens on and at most 255 characters")
		return
	}

	// A Minecraft account that is already linked is a 409 with its Nebula
	// UUID, which is what a reinstall recovers from (§6.2).
	if linked, err := s.db.UserByMinecraftUUID(r.Context(), minecraft); err == nil {
		writeAlreadyLinked(w, linked.NebulaUUID.String())
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, err)
		return
	}

	state, err := id.NewState()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	code, err := id.NewCode()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	attempt := store.LinkCode{
		StateHash:   id.Hash(state),
		CodeHash:    id.Hash(code),
		Minecraft:   minecraft,
		DisplayName: name,
		ReturnURL:   returnURL,
		ExpiresAt:   s.now().Add(store.LinkLifetime),
	}
	if err := s.db.CreateLinkCode(r.Context(), attempt); err != nil {
		s.fail(w, r, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, linkStartResponse{
		State: state,
		Code:  code,
		// The page a player confirms the code on belongs to the website:
		// the API's own address is not a page, so the address of the API is
		// never put here.
		URL:       s.siteURL + "/link?code=" + url.QueryEscape(code),
		ExpiresIn: int(store.LinkLifetime / time.Second),
	})
}

// handleLinkState is the launcher's poll (§6.3). The token pair is returned in
// exactly one answer, and a second poll is a 410 instead of a second pair.
func (s *Server) handleLinkState(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	if !s.allow(w, "auth:"+s.ip(r), ruleAuth, 1) {
		return
	}

	state := strings.TrimSpace(r.PathValue("state"))
	if state == "" || len(state) > maxState {
		writeError(w, http.StatusNotFound, "not_found", "no such linking attempt")
		return
	}
	stateHash := id.Hash(state)

	attempt, err := s.db.LinkCodeByState(r.Context(), stateHash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no such linking attempt")
			return
		}
		s.fail(w, r, err)
		return
	}
	if attempt.ConsumedAt.Valid || !s.now().Before(attempt.ExpiresAt) {
		writeGone(w)
		return
	}
	if !attempt.ConfirmedBy.Valid {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, linkPollResponse{Status: "pending"})
		return
	}

	session, err := s.db.ClaimLink(r.Context(), stateHash)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "no such linking attempt")
		case errors.Is(err, store.ErrExpired), errors.Is(err, store.ErrConsumed):
			writeGone(w)
		case errors.Is(err, store.ErrPending):
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, linkPollResponse{Status: "pending"})
		default:
			s.fail(w, r, err)
		}
		return
	}

	profile := s.profile(r.Context(), session.User)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, linkPollResponse{
		Status: "confirmed",
		User:   &profile,
		Tokens: &tokensJSON{
			Access:    session.Access,
			Refresh:   session.Refresh,
			ExpiresIn: secondsUntil(session.ExpiresAt, s.now()),
		},
	})
}

// handleLinkConfirm is the site's confirmation (§6.3).
//
// The proof is the site's own session, never a UUID in the body: the request
// carries the cookie, the verifier says which Minecraft UUID it proved, and
// that is what is compared with the attempt.
func (s *Server) handleLinkConfirm(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	if !s.allow(w, "auth:"+s.ip(r), ruleAuth, 1) {
		return
	}

	session, ok := siteSession(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	var request linkConfirmRequest
	if !decodeJSON(w, r, maxLinkBody, &request) {
		return
	}
	code := normalizeCode(request.Code)
	if !validCode(code) {
		writeError(w, http.StatusBadRequest, "invalid_request", "code is not a linking code")
		return
	}

	verified, err := s.site.Verify(r.Context(), session)
	if err != nil {
		switch {
		case errors.Is(err, siteauth.ErrUnauthorized):
			writeUnauthorized(w)
		case errors.Is(err, siteauth.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, "site_auth_unavailable",
				"no site session verifier is configured")
		default:
			s.fail(w, r, err)
		}
		return
	}
	name := strings.TrimSpace(verified.DisplayName)
	if !namePattern.MatchString(name) {
		writeError(w, http.StatusServiceUnavailable, "site_auth_unavailable",
			"the site session carried no usable Minecraft name")
		return
	}

	user, err := s.db.LinkConfirm(r.Context(), id.Hash(code), verified.MinecraftUUID, name)
	if err != nil {
		var linked *store.ErrAlreadyLinked
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "code_unknown", "no linking attempt has that code")
		case errors.Is(err, store.ErrExpired), errors.Is(err, store.ErrConsumed):
			writeError(w, http.StatusGone, "code_expired", "the linking code has expired")
		case errors.Is(err, store.ErrMismatch):
			writeError(w, http.StatusConflict, "uuid_mismatch",
				"the site proved another Minecraft account")
		case errors.As(err, &linked):
			writeAlreadyLinked(w, linked.User.NebulaUUID.String())
		default:
			s.fail(w, r, err)
		}
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, linkConfirmResponse{
		Linked:        true,
		MinecraftUUID: verified.MinecraftUUID.String(),
		NebulaUUID:    user.NebulaUUID.String(),
	})
}

// siteSession reads the site's cookie. A cookie that is absent is not an
// error here: the handler answers the contract's 401 for it.
func siteSession(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(siteSessionCookie)
	if err != nil {
		return "", false
	}
	value := strings.TrimSpace(cookie.Value)
	if value == "" {
		return "", false
	}
	return value, true
}

// validReturnURL checks the launcher's loopback callback (§6.2, §9.8).
//
// The launcher listens on this machine and nowhere else, so the address a
// person is sent back to must be one of this machine's own: localhost, an
// address in 127.0.0.0/8 or ::1, with a port it may listen on and a plain
// path. A public name or address is refused, because a linking code is what
// an attacker would use to send a person somewhere of their choosing.
func validReturnURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxReturnURL {
		return "", false
	}
	// A backslash is a separator in a browser and a plain character in
	// net/url, and a fragment is a second address inside the first, so both
	// are refused before anything is parsed.
	if strings.ContainsAny(raw, "\\#") {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || parsed.User != nil || parsed.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		// An address without a port means 80 or 443, where the launcher
		// does not listen.
		return "", false
	}
	if !validPort(port) || !loopbackHost(host) {
		return "", false
	}
	if !validCallbackPath(parsed.Path) {
		return "", false
	}
	return raw, true
}

// validPort is a whole port between 1 and 65535, without a sign or a space.
func validPort(port string) bool {
	if port == "" || strings.TrimSpace(port) != port {
		return false
	}
	for _, char := range port {
		if char < '0' || char > '9' {
			return false
		}
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1 && number <= 65535
}

// loopbackHost is localhost, an address in 127.0.0.0/8, or ::1.
func loopbackHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return address.Unmap().IsLoopback()
}

// validCallbackPath is an absolute path without the ambiguity of a doubled
// slash, a parent step or a control character.
func validCallbackPath(path string) bool {
	if path == "" {
		return true
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return false
	}
	if strings.Contains(path, "..") || strings.Contains(path, "//") || strings.Contains(path, "\\") {
		return false
	}
	for _, char := range path {
		if char < 0x20 || char == 0x7F {
			return false
		}
	}
	return true
}

// normalizeCode is the code as it is typed and as it was made: upper case,
// without the spaces a person copies with it.
func normalizeCode(raw string) string {
	raw = strings.ToUpper(strings.TrimSpace(raw))
	return strings.Join(strings.Fields(raw), "")
}

// validCode is the shape of §6.2: NBL-XXXX-XXXX.
func validCode(code string) bool {
	if len(code) != len("NBL-XXXX-XXXX") || !strings.HasPrefix(code, "NBL-") {
		return false
	}
	groups := strings.Split(strings.TrimPrefix(code, "NBL-"), "-")
	if len(groups) != 2 {
		return false
	}
	for _, group := range groups {
		if len(group) != 4 {
			return false
		}
		for _, char := range group {
			if !strings.ContainsRune("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", char) {
				return false
			}
		}
	}
	return true
}
