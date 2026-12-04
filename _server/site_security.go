package main

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

var sitePageRoutes = map[string]string{
	"/security":        "security.html",
	"/security-center": "security.html",
	"/version-history": "version-history.html",
	"/privacy":         "privacy.html",
	"/terms":           "terms.html",
	"/eula":            "eula.html",
	"/contact":         "contact.html",
	"/faq":             "faq.html",
}

func sitePageFile(path string) (string, bool) {
	if path != "/" {
		path = strings.TrimSuffix(path, "/")
	}
	file, ok := sitePageRoutes[path]
	return file, ok
}

func siteSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self' data: blob:; script-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com data:; connect-src 'self'; upgrade-insecure-requests")
		if requestProtocol(r) == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (a *authService) sameOrigin(r *http.Request) bool {
	// Prefer Origin when browsers send it. If it is absent (some mail clients,
	// embedded browsers and privacy settings omit it for form submissions),
	// fall back to Referer, then to Fetch Metadata. An explicitly foreign
	// Origin/Referer is always rejected.
	allowed := map[string]bool{"https://nebula.xyz.ci": true}
	if configured, err := url.Parse(a.publicURL); err == nil && configured.Scheme != "" && configured.Host != "" {
		allowed[strings.ToLower(configured.Scheme+"://"+configured.Host)] = true
	}
	matches := func(raw string) bool {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil {
			return false
		}
		return allowed[strings.ToLower(u.Scheme+"://"+u.Host)]
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return matches(origin)
	}
	if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
		return matches(referer)
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "same-origin")
}

func (a *authService) requireSameOriginJSON(w http.ResponseWriter, r *http.Request) bool {
	if !a.sameOrigin(r) {
		jsonReply(w, http.StatusForbidden, map[string]string{"error": "cross_origin_request"})
		return false
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	if mediaType != "application/json" {
		jsonReply(w, http.StatusUnsupportedMediaType, map[string]string{"error": "application_json_required"})
		return false
	}
	return true
}

func (a *authService) requireSameOriginForm(w http.ResponseWriter, r *http.Request) bool {
	if !a.sameOrigin(r) {
		http.Error(w, "Запрос отклонён.", http.StatusForbidden)
		return false
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	if mediaType != "application/x-www-form-urlencoded" && mediaType != "multipart/form-data" {
		http.Error(w, "Некорректный тип запроса.", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

func (a *authService) allowRequest(w http.ResponseWriter, r *http.Request, action string, limit int, window time.Duration) bool {
	ip := clientAddressFromRequest(r)
	key := action + ":" + ip
	now := time.Now()
	a.rateMu.Lock()
	if a.rateBuckets == nil {
		a.rateBuckets = make(map[string]rateBucket)
	}
	bucket, exists := a.rateBuckets[key]
	if !exists || now.Sub(bucket.started) >= window {
		bucket = rateBucket{started: now, lastSeen: now}
	}
	bucket.lastSeen = now
	if bucket.count >= limit {
		retryAfter := time.Until(bucket.started.Add(window))
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		a.rateBuckets[key] = bucket
		a.rateMu.Unlock()
		w.Header().Set("Retry-After", strconvItoaCeil(retryAfter))
		jsonReply(w, http.StatusTooManyRequests, map[string]string{"error": "rate_limited", "message": "Слишком много запросов. Попробуйте позже."})
		return false
	}
	bucket.count++
	a.rateBuckets[key] = bucket
	if len(a.rateBuckets) > 10000 {
		for k, v := range a.rateBuckets {
			if now.Sub(v.lastSeen) > 2*time.Hour {
				delete(a.rateBuckets, k)
			}
		}
		for len(a.rateBuckets) > 8000 {
			var oldestKey string
			var oldest time.Time
			for k, v := range a.rateBuckets {
				if oldestKey == "" || v.lastSeen.Before(oldest) {
					oldestKey, oldest = k, v.lastSeen
				}
			}
			delete(a.rateBuckets, oldestKey)
		}
	}
	a.rateMu.Unlock()
	return true
}

func clientAddress(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(remote); ip != nil {
		return ip.String()
	}
	if remote == "" {
		return "unknown"
	}
	return remote
}

func requestProtocol(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if trustedProxy(r) {
		proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")))
		if i := strings.IndexByte(proto, ','); i >= 0 {
			proto = strings.TrimSpace(proto[:i])
		}
		if proto == "https" || proto == "http" {
			return proto
		}
	}
	return "http"
}

func clientAddressFromRequest(r *http.Request) string {
	remote := clientAddress(r.RemoteAddr)
	if !trustedProxy(r) {
		return remote
	}
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for i := len(forwarded) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(forwarded[i]))
		if ip == nil {
			continue
		}
		if !trustedProxyIP(ip) {
			return ip.String()
		}
	}
	return remote
}

func trustedProxy(r *http.Request) bool {
	ipText := clientAddress(r.RemoteAddr)
	ip := net.ParseIP(ipText)
	if ip == nil {
		return false
	}
	if trustedProxyIP(ip) {
		return true
	}
	for _, raw := range strings.Split(os.Getenv("TRUSTED_PROXY_CIDRS"), ",") {
		_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func trustedProxyIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func strconvItoaCeil(d time.Duration) string {
	seconds := int64(d / time.Second)
	if d%time.Second != 0 {
		seconds++
	}
	if seconds < 1 {
		seconds = 1
	}
	return strconv.FormatInt(seconds, 10)
}
