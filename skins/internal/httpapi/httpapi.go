// Package httpapi is Nebula Skins' HTTP surface.
//
// Every route of docs/CONTRACT-SKINS.md §6 is registered here and is served by
// the store, the skin files and the site's verifier: no route answers a value
// this service did not read or write. The request log carries the method, the
// route, the status and the duration, and never a header, a body, a query string
// or a token (§9.9).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	skinsconfig "github.com/nebula-client/installer/skins/internal/config"
	"github.com/nebula-client/installer/skins/internal/health"
	"github.com/nebula-client/installer/skins/internal/licence"
	"github.com/nebula-client/installer/skins/internal/ratelimit"
	"github.com/nebula-client/installer/skins/internal/siteauth"
	"github.com/nebula-client/installer/skins/internal/storage"
	"github.com/nebula-client/installer/skins/internal/store"
)

// maxJSONBody is the largest JSON body this API reads: every body it accepts is
// a few short fields.
const maxJSONBody = 8 << 10

// Config is what the service's handler needs.
type Config struct {
	// Checks answers /healthz.
	Checks health.Checker
	// Store is the database the handlers use.
	Store *store.DB
	// Files is the skin directory the handlers write and read.
	Files *storage.Store
	// Site proves a site session. A nil provider refuses every confirmation.
	Site siteauth.Provider
	// Logger is the service's log. A nil logger is slog's default.
	Logger *slog.Logger
	// PublicBaseURL is the address clients and the site use, without a
	// trailing slash.
	PublicBaseURL string
	// SiteURL is the website's own address, without a trailing slash. A
	// player confirms a linking code there, so the URL a linking attempt
	// answers with is built from it: the API's own address is not a page.
	SiteURL string
	// Now is the clock, which a test replaces.
	Now func() time.Time
	// Limiter is the limiter, which a test replaces with its own clock.
	Limiter *ratelimit.Limiter
	// TrustedProxies are the proxies whose forwarded address is believed
	// (§5). A request from any other address is counted by its own.
	TrustedProxies []netip.Prefix
	// Owners are the Nebula UUIDs of the catalog's owners: the only source
	// of the administrative role, decided here and never read from a client.
	// An empty list accepts no administrative call.
	Owners []string
	// Licences issues the signed launch ticket. A nil signer is a deployment
	// that issues none: the licence routes answer licence_unavailable and no
	// launch is verified, which is the direction a licence fails in.
	Licences *licence.Signer
}

// Server is the state one handler holds.
type Server struct {
	checks        health.Checker
	db            *store.DB
	files         *storage.Store
	site          siteauth.Provider
	logger        *slog.Logger
	publicBaseURL string
	siteURL       string
	now           func() time.Time
	limits        *ratelimit.Limiter
	ips           *ipResolver
	owners        []string
	licences      *licence.Signer
}

// New builds the service's handler: every route of §6, the contract's JSON
// errors for everything else, and the middleware that logs and recovers.
func New(cfg Config) http.Handler {
	s := &Server{
		checks:        cfg.Checks,
		db:            cfg.Store,
		files:         cfg.Files,
		site:          cfg.Site,
		logger:        cfg.Logger,
		publicBaseURL: strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/"),
		siteURL:       strings.TrimRight(strings.TrimSpace(cfg.SiteURL), "/"),
		now:           cfg.Now,
		limits:        cfg.Limiter,
		ips:           newIPResolver(cfg.TrustedProxies),
		owners:        normalizeOwners(cfg.Owners),
		licences:      cfg.Licences,
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	if s.limits == nil {
		s.limits = ratelimit.New(nil)
	}
	if s.site == nil {
		s.site = siteauth.Unconfigured{}
	}
	if s.siteURL == "" {
		// A handler built without a site address still answers a linking
		// attempt, and the page it names is the website's own: a build that
		// forgot the value must not point a player at the API.
		s.siteURL = strings.TrimRight(skinsconfig.DefaultSiteURL, "/")
	}

	mux := http.NewServeMux()
	// Every route carries its name, so the log says which route a request
	// reached without ever writing the path a state or a code travels in.
	// The patterns carry no method, so the wrong method answers this
	// service's JSON 405 with an Allow header rather than the mux's text.
	route := func(pattern, name string, handler http.HandlerFunc) {
		// The name is put on the request before the log wraps the handler,
		// so the line names the route and never the path it reached.
		withName := withRoute(name, withRequestLog(withRecovery(handler, s.logger), s.logger))
		mux.Handle(pattern, withName)
	}
	route("/healthz", "GET /healthz", s.handleHealth)
	route("/v1/link/start", "POST /v1/link/start", s.handleLinkStart)
	route("/v1/link/confirm", "POST /v1/link/confirm", s.handleLinkConfirm)
	route("/v1/link/{state}", "GET /v1/link/{state}", s.handleLinkState)
	route("/v1/me", "GET /v1/me", s.handleMe)
	route("/v1/me/skin", "POST, DELETE /v1/me/skin", s.handleSkin)
	route("/v1/me/skins", "GET /v1/me/skins", s.handleMySkins)
	route("/v1/me/cape", "POST, DELETE /v1/me/cape", s.handleCapeChoice)
	route("/v1/capes", "GET /v1/capes", s.handleCapes)
	route("/v1/capes/{id}/image.png", "GET /v1/capes/{id}/image.png", s.handleCapeImage)
	route("/v1/admin/capes", "GET, POST /v1/admin/capes", s.handleAdminCapes)
	route("/v1/admin/capes/{id}", "PATCH, DELETE /v1/admin/capes/{id}", s.handleAdminCape)
	route("/v1/cosmetics", "POST /v1/cosmetics", s.handleCosmetics)
	// The game's own profile route: the name the launcher wrote down, and the
	// skin and cape of the account that holds it. It is additive, so every
	// route above answers exactly as it did.
	route("/client/cosmetics", "GET /client/cosmetics", s.handleGameCosmetics)
	route("/v1/tokens/refresh", "POST /v1/tokens/refresh", s.handleRefresh)
	route("/v1/logout", "POST /v1/logout", s.handleLogout)
	// The second identity: a Nebula Account registers and signs in with a name
	// and a password, and no Microsoft chain is involved.
	route("/v1/account/register", "POST /v1/account/register", s.handleRegister)
	route("/v1/account/login", "POST /v1/account/login", s.handleLogin)
	route("/v1/me/official", "POST /v1/me/official", s.handleOfficial)
	// The Nebula licence: the seats of this account's devices, and the
	// short-lived ticket a launch is verified with.
	route("/v1/licence", "GET, DELETE /v1/licence", s.handleLicence)
	route("/v1/licence/activate", "POST /v1/licence/activate", s.handleLicenceActivate)
	route("/v1/licence/revoke", "POST /v1/licence/revoke", s.handleLicenceRevoke)
	route("/v1/licence/ticket", "POST /v1/licence/ticket", s.handleLicenceTicket)
	route("/v1/licence/key", "GET /v1/licence/key", s.handleLicenceKey)
	route("/v1/users/{uuid}", "GET /v1/users/{uuid}", s.handleProfile)
	route("/v1/users/{uuid}/skin.png", "GET /v1/users/{uuid}/skin.png", s.handleSkinPNG)
	route("/v1/lookup/minecraft", "POST /v1/lookup/minecraft", s.handleLookupBatch)
	route("/v1/lookup/minecraft/{uuid}", "GET /v1/lookup/minecraft/{uuid}", s.handleLookupOne)
	route("/", "unmatched", s.handleUnknown)

	return withSecurityHeaders(mux)
}

// routeKey is the context key of a route's name.
type routeKey struct{}

// withRoute puts the name of one route on the request, so a log line names it
// and nothing a request carries.
func withRoute(name string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), routeKey{}, name)))
	})
}

// routeOf is the route a request reached, and never its path: the poll's path
// carries its state, which is a secret the log must not have (§9.9).
func routeOf(r *http.Request) string {
	if name, ok := r.Context().Value(routeKey{}).(string); ok {
		return name
	}
	return "unmatched"
}

// handleHealth answers GET /healthz (§6.1).
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	report, code := s.checks.Check(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, code, report)
}

// handleUnknown answers every path that no route claims with the contract's
// error shape, so a client never has to parse HTML from this service.
func (s *Server) handleUnknown(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
}

// errorBody is the error shape of §6.
type errorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	// RetryAfter is the seconds a 429 asks the caller to wait.
	RetryAfter int `json:"retryAfter,omitempty"`
	// NebulaUUID is the link a 409 already_linked names (§6.2).
	NebulaUUID string `json:"nebulaUuid,omitempty"`
}

// writeJSON writes one body with its status code.
func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	if body == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}

// writeError writes the contract's error shape, which is never cached (§8).
func writeError(w http.ResponseWriter, code int, name, message string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, code, errorBody{Error: name, Message: message})
}

// writeUnauthorized is the one refusal of §6.6 for a token that is missing,
// expired or revoked.
func writeUnauthorized(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, "unauthorized", "the token is missing, expired or revoked")
}

// writeAlreadyLinked is the 409 of §6.2, with the link a reinstall needs.
func writeAlreadyLinked(w http.ResponseWriter, nebulaUUID string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusConflict, errorBody{
		Error:      "already_linked",
		Message:    "that Minecraft account is linked to another Nebula user",
		NebulaUUID: nebulaUUID,
	})
}

// writeGone is the 410 of the launcher's poll (§6.3): the attempt is over, and
// the launcher starts again rather than waiting.
func writeGone(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusGone, linkPollResponse{Status: "expired"})
}

// allowed checks the method of a route whose pattern carries none, and answers
// the contract's 405 with the methods it does serve.
func allowed(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, method := range methods {
		if r.Method == method {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
		"use "+strings.Join(methods, " or "))
	return false
}

// decodeJSON reads one JSON body with a bound, and answers its own refusal.
func decodeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	if err := decoder.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large",
				"the body is larger than this endpoint accepts")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_request",
			"the body is not the JSON this endpoint expects")
		return false
	}
	return true
}

// authenticate proves the bearer token of a request (§6.5).
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (store.Auth, bool) {
	raw, ok := bearerToken(r)
	if !ok {
		writeUnauthorized(w)
		return store.Auth{}, false
	}
	auth, err := s.db.Authenticate(r.Context(), raw)
	if err != nil {
		if errors.Is(err, store.ErrUnauthorized) {
			writeUnauthorized(w)
			return store.Auth{}, false
		}
		s.fail(w, r, err)
		return store.Auth{}, false
	}
	return auth, true
}

// bearerToken reads the Authorization header. Nothing else is accepted, and no
// query parameter is one.
func bearerToken(r *http.Request) (string, bool) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return "", false
	}
	scheme, value, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	return value, true
}

// ip is the address a request's rate limit is counted against (§5): the
// client behind a trusted proxy, and the peer otherwise.
func (s *Server) ip(r *http.Request) string {
	return s.ips.ip(r)
}

// fail answers a failure of this service's own without echoing it: the caller
// gets one code, and the log gets the error and the route, never a token.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("request failed",
		"method", r.Method, "route", routeOf(r), "error", err)
	writeError(w, http.StatusInternalServerError, "internal", "the request could not be handled")
}

// statusWriter remembers the status code for the request log.
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(p)
	s.bytes += n
	return n, err
}

// withSecurityHeaders marks every answer as not to be sniffed, which is what a
// body of PNG bytes and a body of JSON both need.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// withRequestLog records one line per request, without anything a request
// carries: the method, the route, the status and how long it took. The route is
// the pattern the mux matched, not the path, because the poll's path carries
// its state.
func withRequestLog(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		writer := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(writer, r)
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		logger.Info("request",
			"method", r.Method,
			"route", routeOf(r),
			"status", status,
			"bytes", writer.bytes,
			"duration", time.Since(started).Round(time.Millisecond).String(),
		)
	})
}

// withRecovery turns a panic into a 500 with the contract's shape, and one log
// line that carries the panic value and not the request.
func withRecovery(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("panic while handling a request",
					"method", r.Method, "route", routeOf(r), "panic", recovered)
				writeError(w, http.StatusInternalServerError, "internal", "the request could not be handled")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// formatTime renders a timestamp as the contract writes one, in UTC.
func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// secondsUntil is the expiresIn of one timestamp.
func secondsUntil(t, now time.Time) int {
	left := t.Sub(now)
	if left < 0 {
		return 0
	}
	return int(left / time.Second)
}

// Probe asks a running service whether it is healthy, for -healthcheck.
func Probe(ctx context.Context, client *http.Client, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
