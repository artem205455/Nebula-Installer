package releaseserve

// The Nebula Skins API behind this server, under one path prefix.
//
// The Skins service is a process of its own: its own MySQL, its own skin files
// and its own vault of tokens. It binds the loopback, where nobody can reach
// it. This server already owns the product's public address, so the API is
// placed behind it as a path — <PUBLIC_BASE_URL>/api/skins/... — and each
// request is passed on with that prefix removed, so the service's own routes
// (/healthz, /v1/me, /v1/link/...) are exactly what docs/CONTRACT-SKINS.md
// describes.
//
// No host, no port and no certificate is added for it, no DNS record changes,
// and every existing route keeps answering as before: the prefix is one more
// branch of the same mux.
//
// Three rules are this file's own, and they are the whole security of the
// proxy. The first is that only the methods the API uses are passed on — GET,
// HEAD, POST, PATCH, DELETE and OPTIONS — and every other one is refused with
// this server's own 405 before the service sees it, because a method that
// reached the service through a route meant for something else is a method
// nobody audited. The second is that the service's own address never leaves
// this process: it is written to the server's log, and a client gets a
// sentence that says the service did not answer. The third is that this
// instance's answer on the prefix itself carries no configuration either —
// whether the service is placed here is an operator's business.

import (
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

const (
	// SkinsPrefix is the public path of the Nebula Skins API on this server.
	// It is a constant and not a setting: a launcher is built with an address
	// that includes it, so a deployment cannot move it silently.
	SkinsPrefix = "/api/skins"

	// ClientPrefix is the public path of the route the game's own client asks
	// for the cosmetics of the profile a player chose. It is a second path on
	// the same address and the same service: the mod asks the host a player
	// already has, and the distribution host keeps answering every release.
	ClientPrefix = "/api/client"

	// skinsDialTimeout bounds a connection to the service, and
	// skinsHeaderTimeout bounds the wait for its answer. Both are short: the
	// service runs on this machine and answers in milliseconds.
	skinsDialTimeout   = 5 * time.Second
	skinsHeaderTimeout = 20 * time.Second
)

// skinsMethods are the methods the Skins API uses, and the only ones this
// server passes on. The list is explicit on purpose: a method is proxied
// because it was written down here, not because the HTTP client happened to
// send it.
var skinsMethods = []string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
}

// skinsHandler is what answers under SkinsPrefix: the proxy when the service
// is placed here, and a refusal when it is not.
func (s *Server) skinsHandler() http.Handler {
	return s.prefixProxy(SkinsPrefix)
}

// clientHandler is what answers under ClientPrefix, the game's own cosmetics
// route: the same service, the same proxy and the same rules.
func (s *Server) clientHandler() http.Handler {
	return s.prefixProxy(ClientPrefix)
}

// prefixProxy passes one path prefix on to the Skins service, with the prefix
// removed and only the methods the API uses.
func (s *Server) prefixProxy(prefix string) http.Handler {
	target, ok := s.skinsTarget()
	if !ok {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.handleSkinsNotConfigured(prefix, w, r)
		})
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = &http.Transport{
		DialContext:           (&net.Dialer{Timeout: skinsDialTimeout}).DialContext,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: skinsHeaderTimeout,
		ExpectContinueTimeout: time.Second,
	}
	// An answer from this service is a short JSON body or one small PNG, so
	// every write is pushed on at once rather than buffered.
	proxy.FlushInterval = -1
	proxy.ErrorLog = slog.NewLogLogger(s.log.Handler(), slog.LevelWarn)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		// The service's address is an operator's detail: it is logged here,
		// where the operator reads it, and never sent to a client.
		s.log.Warn("the Nebula Skins service did not answer",
			"route", r.Method+" "+prefix, "error", err)
		s.writeError(w, r, newError(CodeSkinsUnavailable,
			"the Nebula Skins service did not answer", nil))
	}

	// The prefix belongs to this server; the service serves its routes at its
	// own root, so the prefix is removed before the request goes on. The
	// method guard is outside that, so a method the API does not use never
	// reaches the service at all.
	return s.skinsMethodGuard(http.StripPrefix(prefix, proxy))
}

// skinsMethodGuard passes on the methods the Skins API uses and refuses every
// other one with this server's own 405. It is the second lock on the same
// door as the per-method routes: a request that reached a handler of this
// server by some other way still cannot reach the service.
func (s *Server) skinsMethodGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, method := range skinsMethods {
			if r.Method == method {
				next.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Allow", strings.Join(skinsMethods, ", "))
		s.writeError(w, r, newError(CodeMethodNotAllowed,
			"the Nebula Skins API does not use "+r.Method, nil))
	})
}

// skinsTarget is the service this server publishes, when it has one.
func (s *Server) skinsTarget() (*url.URL, bool) {
	if !s.cfg.hasSkins() {
		return nil, false
	}
	target, err := url.Parse(s.cfg.SkinsURL)
	if err != nil || target.Host == "" {
		// ValidateSkins refuses this before the listener starts, so a running
		// server cannot be here; a refusal is still better than a panic.
		return nil, false
	}
	return target, true
}

// handleSkinsNotConfigured answers a prefix on an instance that does not
// publish the service. The sentence is for a player's window: an operator
// reads the cause in the log, and this server's environment is not a client's
// business.
func (s *Server) handleSkinsNotConfigured(prefix string, w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, newError(CodeSkinsNotConfigured,
		"the Nebula Skins API is not available on this instance", nil))
}

// handleSkinsPrefix answers the prefix itself. Every real route belongs to the
// service (/healthz, /v1/...), so a request for the prefix alone is answered
// here with the route's own name and nothing else: no service address, and no
// word about this instance's configuration.
func (s *Server) handleSkinsPrefix(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":   "Nebula Skins",
		"prefix": SkinsPrefix,
	})
}
