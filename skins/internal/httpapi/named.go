package httpapi

// A Nebula Account that a player registers and signs in to in the launcher.
//
// It is the second of the two identities of docs/CONTRACT-SKINS.md §2.1, and it
// is independent of the Microsoft one: no Minecraft licence is checked here, the
// game it starts is offline, and its cosmetics are this catalog's. The two are
// never mixed — a login is this route and a Microsoft sign-in is the launcher's
// own chain — and a name is unique only inside one identity, so a Nebula
// Account may play under the same name as a Microsoft account.
//
// The password is never stored: internal/secret's PBKDF2 value is, and a login
// recomputes it. A login for a name no Nebula Account holds and a login with a
// wrong password are the same 401, so a caller cannot ask which names exist.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/secret"
	"github.com/nebula-client/installer/skins/internal/store"
)

// namedRequest is the body of POST /v1/account/register and /v1/account/login.
type namedRequest struct {
	Nick     string `json:"nick"`
	Password string `json:"password"`
}

// namedSession is the answer of both: the account and the tokens that prove it,
// which is the pair the launcher keeps in its vault.
type namedSession struct {
	User   profileJSON `json:"user"`
	Tokens tokensJSON  `json:"tokens"`
}

// handleRegister answers POST /v1/account/register: one Nebula Account, its
// name, its password and its tokens.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	if !s.allow(w, "register:"+s.ip(r), ruleAuth, 1) {
		return
	}
	var request namedRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return
	}
	nick := strings.TrimSpace(request.Nick)
	if !validNick(nick) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"nick must be a Minecraft name of 1 to 16 letters, digits or underscores")
		return
	}
	if problem := secret.Problem(request.Password); problem != "" {
		writeError(w, http.StatusBadRequest, "invalid_request", problem)
		return
	}
	hash, err := secret.Hash(request.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	uuid, err := id.NewUUID()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	user, err := s.db.CreateRegisteredAccount(r.Context(), uuid, id.OfflineUUID(nick), nick, hash)
	if err != nil {
		if errors.Is(err, store.ErrAlreadyExists) {
			writeError(w, http.StatusConflict, "nick_taken",
				"a Nebula Account already plays under that name")
			return
		}
		s.fail(w, r, err)
		return
	}
	s.writeNamedSession(w, r, user)
}

// handleLogin answers POST /v1/account/login: the tokens of one Nebula
// Account, and nothing at all when the name or the password is not its own.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	if !s.allow(w, "login:"+s.ip(r), ruleAuth, 1) {
		return
	}
	var request namedRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return
	}
	nick := strings.TrimSpace(request.Nick)
	if !validNick(nick) {
		// A shape this service cannot hold is the same refusal as a wrong
		// password: a 400 here would say which names exist.
		writeUnauthorized(w)
		return
	}
	user, err := s.db.UserByNamed(r.Context(), nick)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeUnauthorized(w)
			return
		}
		s.fail(w, r, err)
		return
	}
	hash, err := s.db.PasswordHash(r.Context(), user.ID)
	if err != nil || !secret.Verify(hash, request.Password) {
		// A row with no password is not a Nebula Account a password opens,
		// and it is the same answer as a wrong one.
		writeUnauthorized(w)
		return
	}
	s.writeNamedSession(w, r, user)
}

// writeNamedSession answers one session: the profile and a fresh token pair.
func (s *Server) writeNamedSession(w http.ResponseWriter, r *http.Request, user store.User) {
	session, err := s.db.IssueSession(r.Context(), user.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, namedSession{
		User: s.profile(r.Context(), user),
		Tokens: tokensJSON{
			Access:    session.Access,
			Refresh:   session.Refresh,
			ExpiresIn: secondsUntil(session.ExpiresAt, s.now()),
		},
	})
}

// officialRequest is the body of POST /v1/me/official.
type officialRequest struct {
	Skin string `json:"skin"`
	Cape string `json:"cape"`
}

// handleOfficial answers POST /v1/me/official: the Mojang addresses a
// Microsoft account shows while it plays through this product.
//
// The launcher writes them after the official sign-in, because the game in a
// Nebula session has no Mojang request of its own: a Nebula player's client has
// to be told what a Microsoft player's official skin is, and this service is
// the only one that both can reach. Only a Microsoft account has them: a Nebula
// Account's cosmetics are the catalog's, and its answer is a 404.
func (s *Server) handleOfficial(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if store.AccountTypeOf(auth.User.AccountType) != store.AccountMicrosoft {
		writeError(w, http.StatusNotFound, "not_found",
			"this account has no official Minecraft cosmetics")
		return
	}
	var request officialRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return
	}
	for _, address := range []string{request.Skin, request.Cape} {
		if address == "" {
			continue
		}
		if !strings.HasPrefix(address, "http://") && !strings.HasPrefix(address, "https://") {
			writeError(w, http.StatusBadRequest, "invalid_request",
				"a skin address is an http or https URL")
			return
		}
		if len(address) > 255 {
			writeError(w, http.StatusBadRequest, "invalid_request",
				"a skin address is at most 255 characters")
			return
		}
	}
	if err := s.db.SetOfficialCosmetics(r.Context(), auth.User.ID, request.Skin, request.Cape); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found",
				"this account has no official Minecraft cosmetics")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
