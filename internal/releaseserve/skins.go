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
// branch of the same mux. An instance without SKINS_URL answers 503 there with
// a message that names the variable, because a deployment without the service
// is a correct deployment of everything else.

import (
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

const (
	// SkinsPrefix is the public path of the Nebula Skins API on this server.
	// It is a constant and not a setting: a launcher is built with an address
	// that includes it, so a deployment cannot move it silently.
	SkinsPrefix = "/api/skins"

	// skinsDialTimeout bounds a connection to the service, and
	// skinsHeaderTimeout bounds the wait for its answer. Both are short: the
	// service runs on this machine and answers in milliseconds.
	skinsDialTimeout   = 5 * time.Second
	skinsHeaderTimeout = 20 * time.Second
)

// skinsHandler is what answers under SkinsPrefix: the proxy when the service
// is placed here, and a refusal that names SKINS_URL when it is not.
func (s *Server) skinsHandler() http.Handler {
	target, ok := s.skinsTarget()
	if !ok {
		return http.HandlerFunc(s.handleSkinsNotConfigured)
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
		s.writeError(w, r, newError(CodeSkinsUnavailable,
			"the Nebula Skins service did not answer at "+s.cfg.SkinsURL, err))
	}

	// The prefix belongs to this server; the service serves its routes at its
	// own root, so the prefix is removed before the request goes on.
	return http.StripPrefix(SkinsPrefix, proxy)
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

// handleSkinsNotConfigured answers the prefix on an instance that does not
// publish the API.
func (s *Server) handleSkinsNotConfigured(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, newError(CodeSkinsNotConfigured,
		"the Nebula Skins API is not placed behind this server: set SKINS_URL to the service's own "+
			"address (for example http://127.0.0.1:39082)", nil))
}

// handleSkinsPrefix answers the prefix itself. Every real route belongs to the
// service (/healthz, /v1/...), so a request for the prefix alone is answered
// here with what this server knows, and not passed on to a path the service
// does not serve.
func (s *Server) handleSkinsPrefix(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":       "Nebula Skins",
		"prefix":     SkinsPrefix,
		"url":        s.cfg.SkinsPublicURL(),
		"configured": s.cfg.hasSkins(),
	})
}
