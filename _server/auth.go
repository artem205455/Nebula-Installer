package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
)

type account struct {
	ID, Nick, Email, PasswordHash string
	Verified                      bool
	CreatedAt                     time.Time
}
type rateBucket struct {
	started  time.Time
	lastSeen time.Time
	count    int
}

type authService struct {
	db                                      *sql.DB
	secret                                  []byte
	mailUser, mailPass, mailFrom, publicURL string
	secureCookie                            bool
	rateMu                                  sync.Mutex
	rateBuckets                             map[string]rateBucket
}

var authEmailRE = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func newAuthService() (*authService, error) {
	secret := strings.TrimSpace(os.Getenv("AUTH_SECRET"))
	if len(secret) < 32 {
		return nil, errors.New("AUTH_SECRET must contain at least 32 characters")
	}
	host := envString("DB_HOST", "127.0.0.1")
	port := envString("DB_PORT", "3306")
	portN, err := strconv.Atoi(port)
	if err != nil || portN < 1 || portN > 65535 {
		return nil, errors.New("DB_PORT must be a valid TCP port")
	}
	name, user, pass := strings.TrimSpace(os.Getenv("DB_NAME")), strings.TrimSpace(os.Getenv("DB_USER")), os.Getenv("DB_PASSWORD")
	if name == "" || user == "" {
		return nil, errors.New("DB_NAME and DB_USER are required for the Nebula panel")
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net = user, pass, "tcp"
	cfg.Addr = net.JoinHostPort(host, strconv.Itoa(portN))
	cfg.DBName = name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.Timeout = parseEnvDuration("DB_TIMEOUT", 5*time.Second)
	cfg.ReadTimeout = parseEnvDuration("DB_READ_TIMEOUT", 10*time.Second)
	cfg.WriteTimeout = parseEnvDuration("DB_WRITE_TIMEOUT", 10*time.Second)
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DB_TLS")), "true") || strings.TrimSpace(os.Getenv("DB_TLS")) == "1" {
		cfg.TLSConfig = "true"
	}
	dsn := cfg.FormatDSN()
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open MySQL: %w", err)
	}
	db.SetMaxOpenConns(envInt("DB_MAX_OPEN_CONNS", 20))
	db.SetMaxIdleConns(envInt("DB_MAX_IDLE_CONNS", 5))
	db.SetConnMaxLifetime(time.Duration(envInt("DB_CONN_MAX_LIFETIME_MIN", 30)) * time.Minute)
	ctx, cancel := contextWithTimeout(10 * time.Second)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect to MySQL: %w", err)
	}
	if err = migrateAuthDB(db); err != nil {
		db.Close()
		return nil, err
	}
	// Cosmetics are an optional extension to the existing account system.
	// A failed cosmetics migration (for example, a missing writable asset
	// directory or restricted CREATE permission) must never disable login,
	// registration, sessions, or email verification.
	a := &authService{db: db, secret: []byte(secret), mailUser: os.Getenv("SMTP_USERNAME"), mailPass: os.Getenv("SMTP_PASSWORD"), mailFrom: strings.TrimSpace(os.Getenv("SMTP_FROM")), publicURL: accountPublicURL(), secureCookie: !strings.EqualFold(os.Getenv("AUTH_COOKIE_SECURE"), "false")}
	if err = a.migrateCosmetics(); err != nil {
		log.Printf("component=nebula-cosmetics enabled=false error=%q; account authentication remains enabled", err)
	} else {
		log.Printf("component=nebula-cosmetics enabled=true")
	}
	if a.mailFrom == "" {
		a.mailFrom = a.mailUser
	}
	go a.pendingRegistrationJanitor()
	return a, nil
}

func accountPublicURL() string {
	raw := strings.TrimRight(strings.TrimSpace(envString("PANEL_PUBLIC_URL", "https://nebula.xyz.ci")), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "https://nebula.xyz.ci"
	}
	if strings.EqualFold(u.Hostname(), "panel.nebula.xyz.ci") {
		u.Host = "nebula.xyz.ci"
	}
	return strings.TrimRight(u.String(), "/")
}

// Kept as a tiny wrapper to keep startup timeout behavior explicit.
func contextWithTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}
func migrateAuthDB(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS nebula_users (id VARCHAR(64) NOT NULL PRIMARY KEY, nick VARCHAR(16) NOT NULL, email VARCHAR(254) NOT NULL, password_hash VARCHAR(255) NOT NULL, verified BOOLEAN NOT NULL DEFAULT FALSE, verify_hash CHAR(64) NULL, verify_expires DATETIME(6) NULL, created_at DATETIME(6) NOT NULL, UNIQUE KEY uq_nebula_users_nick (nick), UNIQUE KEY uq_nebula_users_email (email), UNIQUE KEY uq_nebula_users_verify (verify_hash)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		`CREATE TABLE IF NOT EXISTS nebula_pending_registrations (id VARCHAR(64) NOT NULL PRIMARY KEY, nick VARCHAR(16) NOT NULL, email VARCHAR(254) NOT NULL, password_hash VARCHAR(255) NOT NULL, verify_hash CHAR(64) NOT NULL, expires_at DATETIME(6) NOT NULL, created_at DATETIME(6) NOT NULL, UNIQUE KEY uq_nebula_pending_nick (nick), UNIQUE KEY uq_nebula_pending_email (email), UNIQUE KEY uq_nebula_pending_verify (verify_hash), KEY ix_nebula_pending_expiry (expires_at)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		`CREATE TABLE IF NOT EXISTS nebula_sessions (token_hash CHAR(64) NOT NULL PRIMARY KEY, user_id VARCHAR(64) NOT NULL, expires_at DATETIME(6) NOT NULL, created_at DATETIME(6) NOT NULL, KEY ix_nebula_sessions_user (user_id), KEY ix_nebula_sessions_expiry (expires_at), CONSTRAINT fk_nebula_sessions_user FOREIGN KEY (user_id) REFERENCES nebula_users(id) ON DELETE CASCADE) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("MySQL schema migration: %w", err)
		}
	}
	return nil
}
func parseEnvDuration(k string, d time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return d
	}
	parsed, err := time.ParseDuration(v)
	if err != nil || parsed <= 0 {
		return d
	}
	return parsed
}
func envInt(k string, d int) int {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return d
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < 1 {
		return d
	}
	return n
}
func envString(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func hashToken(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func (a *authService) sessionHash(s string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(s))
	return hex.EncodeToString(m.Sum(nil))
}
func pbkdf2(password, salt []byte, iter int) []byte {
	mac := hmac.New(sha256.New, password)
	mac.Write(salt)
	mac.Write([]byte{0, 0, 0, 1})
	u := mac.Sum(nil)
	out := append([]byte(nil), u...)
	for i := 1; i < iter; i++ {
		mac = hmac.New(sha256.New, password)
		mac.Write(u)
		u = mac.Sum(nil)
		for j := range out {
			out[j] ^= u[j]
		}
	}
	return out
}
func passwordHash(p string) (string, error) {
	salt := make([]byte, 16)
	if _, e := rand.Read(salt); e != nil {
		return "", e
	}
	sum := pbkdf2([]byte(p), salt, 310000)
	return fmt.Sprintf("pbkdf2-sha256$310000$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(sum)), nil
}
func passwordOK(p, encoded string) bool {
	v := strings.Split(encoded, "$")
	if len(v) != 4 || v[0] != "pbkdf2-sha256" {
		return false
	}
	var n int
	if _, e := fmt.Sscanf(v[1], "%d", &n); e != nil || n < 100000 || n > 1000000 {
		return false
	}
	salt, e := base64.RawStdEncoding.DecodeString(v[2])
	if e != nil {
		return false
	}
	want, e := base64.RawStdEncoding.DecodeString(v[3])
	if e != nil {
		return false
	}
	got := pbkdf2([]byte(p), salt, n)
	return len(got) == len(want) && subtle.ConstantTimeCompare(got, want) == 1
}
func (a *authService) sendVerification(email, nick, token string) error {
	if a.mailFrom == "" {
		return errors.New("SMTP_FROM is not configured")
	}
	u := a.publicURL + "/verify?token=" + url.QueryEscape(token)
	subject := "Подтвердите адрес электронной почты · Nebula"
	name := html.EscapeString(nick)
	link := html.EscapeString(u)
	body := fmt.Sprintf(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="dark"><title>Nebula Account — подтверждение почты</title></head>
<body style="margin:0;padding:0;background-color:#080d16;font-family:Arial,Helvetica,sans-serif;color:#e8eef8">
<div style="display:none;max-height:0;overflow:hidden;opacity:0">Подтвердите адрес, чтобы завершить регистрацию Nebula Account.</div>
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background:#080d16"><tr><td align="center" style="padding:42px 16px">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="max-width:520px;background:#111a28;border:1px solid #26364b;border-radius:14px">
<tr><td style="padding:26px 30px;border-bottom:1px solid #26364b"><table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr><td width="36" height="36" align="center" valign="middle" style="background:#167fe5;border-radius:9px;color:#fff;font-size:20px;font-weight:bold">N</td><td style="padding-left:12px;color:#f3f7ff;font-size:17px;font-weight:bold;letter-spacing:1.8px">NEBULA <span style="color:#83a6ce;font-size:10px;letter-spacing:1.4px">ACCOUNT</span></td></tr></table></td></tr>
<tr><td style="padding:34px 30px 30px"><p style="margin:0 0 12px;color:#65b4ff;font-size:11px;font-weight:bold;letter-spacing:1.8px">ПОДТВЕРЖДЕНИЕ ПОЧТЫ</p><h1 style="margin:0 0 18px;color:#f4f7fc;font-size:25px;line-height:1.3;font-weight:700">Завершите создание аккаунта</h1><p style="margin:0 0 12px;color:#dbe5f2;font-size:15px;line-height:1.65">Здравствуйте, <strong>%s</strong>.</p><p style="margin:0 0 26px;color:#aebdd0;font-size:14px;line-height:1.75">Нажмите кнопку ниже, чтобы подтвердить адрес электронной почты и активировать Nebula Account.</p>
<table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr><td align="center" bgcolor="#167fe5" style="border-radius:8px"><a href="%s" style="display:inline-block;padding:14px 24px;color:#ffffff;text-decoration:none;font-size:14px;font-weight:bold">Подтвердить почту</a></td></tr></table>
<p style="margin:26px 0 7px;color:#8294aa;font-size:12px;line-height:1.6">Если кнопка не открывается, скопируйте эту ссылку:</p><p style="margin:0;word-break:break-all;font-size:12px;line-height:1.7"><a href="%s" style="color:#78bdff;text-decoration:underline">%s</a></p></td></tr>
<tr><td style="padding:19px 30px 23px;background:#0d1521;border-top:1px solid #26364b;border-radius:0 0 14px 14px"><p style="margin:0;color:#9aabc0;font-size:12px;line-height:1.7">Ссылка действительна <strong style="color:#d8e3f1">5 минут</strong>. Если вы не регистрировались в Nebula, просто проигнорируйте письмо.</p><p style="margin:13px 0 0;color:#657991;font-size:11px">Автоматическое письмо Nebula Account. Отвечать на него не нужно.</p></td></tr>
</table></td></tr></table></body></html>`, name, link, link, link)
	// Mailjet's HTTPS Send API uses port 443. This avoids outbound SMTP
	// restrictions common on shared container hosts while keeping TLS hostname
	// verification enabled. SMTP settings remain the Mailjet API key/secret.
	return a.sendMailjetAPI(email, nick, subject, body, u)
}

// sendMailjetAPI delivers a verification message through Mailjet's HTTPS API.
// The API key/secret are the same credentials configured as SMTP_USERNAME and
// SMTP_PASSWORD in the existing .env file. DNS is resolved through pinned DoH
// endpoints so a broken Docker embedded resolver does not block delivery.
func (a *authService) sendMailjetAPI(email, nick, subject, htmlBody, verificationURL string) error {
	if strings.TrimSpace(a.mailUser) == "" || strings.TrimSpace(a.mailPass) == "" {
		return errors.New("Mailjet API credentials are missing: SMTP_USERNAME/SMTP_PASSWORD must contain the API key and secret key")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	ips, err := lookupHostDoH(ctx, "api.mailjet.com")
	if err != nil {
		return fmt.Errorf("Mailjet API DNS lookup failed: %w", err)
	}
	payload := map[string]any{
		"Messages": []any{map[string]any{
			"From":     map[string]string{"Email": a.mailFrom, "Name": "Nebula"},
			"To":       []any{map[string]string{"Email": email, "Name": nick}},
			"Subject":  subject,
			"TextPart": "Подтвердите адрес электронной почты для завершения регистрации Nebula в течение 5 минут: " + verificationURL,
			"HTMLPart": htmlBody,
		}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Mailjet request: %w", err)
	}
	endpoint := "https://api.mailjet.com/v3.1/send"
	var failures []string
	for _, ip := range ips {
		transport := &http.Transport{
			Proxy: nil,
			DialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 7 * time.Second, KeepAlive: 20 * time.Second}).DialContext(dialCtx, "tcp", net.JoinHostPort(ip.IP.String(), "443"))
			},
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   7 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			DisableKeepAlives:     true,
		}
		client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
		if reqErr != nil {
			transport.CloseIdleConnections()
			return reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.SetBasicAuth(a.mailUser, a.mailPass)
		resp, doErr := client.Do(req)
		if doErr != nil {
			failures = append(failures, ip.IP.String()+": "+doErr.Error())
			transport.CloseIdleConnections()
			continue
		}
		responseBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		transport.CloseIdleConnections()
		if readErr != nil {
			return fmt.Errorf("read Mailjet response: %w", readErr)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("Mailjet API returned HTTP %d: %s", resp.StatusCode, sanitizeMailjetResponse(responseBytes))
		}
		var result struct {
			Messages []struct {
				Status string `json:"Status"`
				Errors []struct {
					ErrorMessage string `json:"ErrorMessage"`
				} `json:"Errors"`
			} `json:"Messages"`
		}
		if err := json.Unmarshal(responseBytes, &result); err != nil {
			return fmt.Errorf("decode Mailjet response: %w", err)
		}
		if len(result.Messages) == 0 {
			return errors.New("Mailjet API returned no message result")
		}
		if !strings.EqualFold(result.Messages[0].Status, "success") {
			if len(result.Messages[0].Errors) > 0 {
				return fmt.Errorf("Mailjet rejected message: %s", result.Messages[0].Errors[0].ErrorMessage)
			}
			return fmt.Errorf("Mailjet message status: %q", result.Messages[0].Status)
		}
		log.Printf("verification_email_accepted provider=mailjet transport=https recipient_domain=%q", email[strings.LastIndex(email, "@")+1:])
		return nil
	}
	return fmt.Errorf("Mailjet HTTPS connection failed: %s", strings.Join(failures, "; "))
}

func sanitizeMailjetResponse(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 1000 {
		s = s[:1000]
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " ")
}

type dohJSONAnswer struct {
	Status int `json:"Status"`
	Answer []struct {
		Type int    `json:"type"`
		Data string `json:"data"`
	} `json:"Answer"`
}

func lookupHostDoH(ctx context.Context, host string) ([]net.IPAddr, error) {
	if net.ParseIP(host) != nil {
		return []net.IPAddr{{IP: net.ParseIP(host)}}, nil
	}
	providers := []struct {
		endpoint string
		ips      []string
	}{
		{endpoint: "https://cloudflare-dns.com/dns-query", ips: []string{"1.1.1.1:443", "1.0.0.1:443"}},
		{endpoint: "https://dns.google/resolve", ips: []string{"8.8.8.8:443", "8.8.4.4:443"}},
	}
	var errs []string
	for _, provider := range providers {
		for _, pinned := range provider.ips {
			transport := &http.Transport{
				Proxy: nil,
				DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", pinned)
				},
				TLSHandshakeTimeout:   5 * time.Second,
				ResponseHeaderTimeout: 5 * time.Second,
				DisableKeepAlives:     true,
			}
			client := &http.Client{Transport: transport, Timeout: 8 * time.Second}
			query, err := url.Parse(provider.endpoint)
			if err != nil {
				transport.CloseIdleConnections()
				continue
			}
			values := query.Query()
			values.Set("name", host)
			values.Set("type", "A")
			query.RawQuery = values.Encode()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, query.String(), nil)
			if err == nil {
				req.Header.Set("Accept", "application/dns-json")
				var response *http.Response
				response, err = client.Do(req)
				if err == nil {
					var result dohJSONAnswer
					if response.StatusCode != http.StatusOK {
						err = fmt.Errorf("DoH HTTP status %d", response.StatusCode)
					} else {
						err = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&result)
						if err == nil && result.Status != 0 {
							err = fmt.Errorf("DNS response status %d", result.Status)
						}
						if err == nil {
							var found []net.IPAddr
							for _, answer := range result.Answer {
								if answer.Type == 1 {
									if ip := net.ParseIP(answer.Data); ip != nil && ip.To4() != nil {
										found = append(found, net.IPAddr{IP: ip})
									}
								}
							}
							if len(found) > 0 {
								response.Body.Close()
								transport.CloseIdleConnections()
								return found, nil
							}
							err = errors.New("no IPv4 address in DNS answer")
						}
					}
					response.Body.Close()
				}
			}
			transport.CloseIdleConnections()
			if err != nil {
				errs = append(errs, pinned+": "+err.Error())
			}
		}
	}
	return nil, fmt.Errorf("all DNS-over-HTTPS resolvers failed: %s", strings.Join(errs, "; "))
}

func (a *authService) handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/auth/register", a.register)
	m.HandleFunc("POST /api/auth/login", a.login)
	m.HandleFunc("POST /api/auth/logout", a.logout)
	m.HandleFunc("GET /api/auth/me", a.me)
	m.HandleFunc("POST /api/auth/password", a.changePasswordAPI)
	m.HandleFunc("/api/cosmetics/skin", a.skinAPI)
	m.HandleFunc("GET /api/cosmetics/capes", a.capesAPI)
	m.HandleFunc("POST /api/cosmetics/capes/select", a.selectCapeAPI)
	m.HandleFunc("POST /api/admin/capes", a.adminCapeAPI)
	m.HandleFunc("POST /api/admin/capes/grant", a.grantCapeAPI)
	m.HandleFunc("GET /api/client/cosmetics", a.clientCosmeticsAPI)
	m.HandleFunc("GET /cosmetics/skins/", a.serveCosmetic)
	m.HandleFunc("GET /cosmetics/capes/", a.serveCosmetic)
	m.HandleFunc("GET /verify", a.verifyPage)
	m.HandleFunc("POST /verify", a.verify)
	m.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := contextWithTimeout(3 * time.Second)
		defer cancel()
		err := a.db.PingContext(ctx)
		status := http.StatusOK
		state := "ok"
		if err != nil {
			status = http.StatusServiceUnavailable
			state = "degraded"
		}
		jsonReply(w, status, map[string]string{"status": state})
	})
	return securityHeaders(m)
}
func (a *authService) register(w http.ResponseWriter, r *http.Request) {
	if !a.allowRequest(w, r, "register", 3, 15*time.Minute) {
		return
	}
	if !a.requireSameOriginJSON(w, r) {
		return
	}
	var in struct {
		Nick     string `json:"nick"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Confirm  string `json:"confirm"`
	}
	if e := decodeJSON(w, r, &in); e != nil {
		jsonReply(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	in.Nick = strings.TrimSpace(in.Nick)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if len(in.Nick) < 3 || len(in.Nick) > 16 || !regexp.MustCompile(`^[A-Za-z0-9_]+$`).MatchString(in.Nick) {
		jsonReply(w, 400, map[string]string{"error": "Никнейм: 3–16 символов, латиница, цифры и _"})
		return
	}
	if !authEmailRE.MatchString(in.Email) || len(in.Email) > 254 {
		jsonReply(w, 400, map[string]string{"error": "Укажите корректный email"})
		return
	}
	if len(in.Password) < 10 || len(in.Password) > 72 || in.Password != in.Confirm {
		jsonReply(w, 400, map[string]string{"error": "Пароль должен быть не короче 10 символов, а поля должны совпадать"})
		return
	}
	a.cleanupPendingRegistrations()
	ph, e := passwordHash(in.Password)
	if e != nil {
		http.Error(w, "internal error", 500)
		return
	}
	token, e := randomToken(32)
	if e != nil {
		http.Error(w, "internal error", 500)
		return
	}
	id, e := randomToken(16)
	if e != nil {
		http.Error(w, "internal error", 500)
		return
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		log.Printf("MySQL pending registration begin failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	defer tx.Rollback()
	var existing int
	e = tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM nebula_users WHERE nick=? OR email=?`, in.Nick, in.Email).Scan(&existing)
	if e != nil {
		log.Printf("MySQL account uniqueness check failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	if existing > 0 {
		jsonReply(w, 409, map[string]string{"error": "Никнейм или email уже занят"})
		return
	}
	_, e = tx.ExecContext(r.Context(), `INSERT INTO nebula_pending_registrations (id,nick,email,password_hash,verify_hash,expires_at,created_at) VALUES (?,?,?,?,?,DATE_ADD(UTC_TIMESTAMP(6), INTERVAL 5 MINUTE),UTC_TIMESTAMP(6))`, id, in.Nick, in.Email, ph, hashToken(token))
	if e != nil {
		if strings.Contains(strings.ToLower(e.Error()), "duplicate") {
			jsonReply(w, 409, map[string]string{"error": "Никнейм или email уже ожидает подтверждения"})
			return
		}
		log.Printf("MySQL pending registration insert failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	if e = tx.Commit(); e != nil {
		log.Printf("MySQL pending registration commit failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	if e = a.sendVerification(in.Email, in.Nick, token); e != nil {
		log.Printf("verification email delivery failed: %v", e)
		jsonReply(w, 503, map[string]string{"error": "Не удалось отправить письмо. Временная заявка будет удалена через 5 минут. Попробуйте зарегистрироваться снова позже."})
		return
	}
	jsonReply(w, 201, map[string]string{"message": "Письмо отправлено. Подтвердите email в течение 5 минут, иначе заявка будет автоматически удалена."})
}

func (a *authService) login(w http.ResponseWriter, r *http.Request) {
	if !a.allowRequest(w, r, "login", 10, 5*time.Minute) {
		return
	}
	if !a.requireSameOriginJSON(w, r) {
		return
	}
	var in struct {
		Nick     string `json:"nick"`
		Password string `json:"password"`
	}
	if e := decodeJSON(w, r, &in); e != nil {
		jsonReply(w, 400, map[string]string{"error": "invalid_request"})
		return
	}
	var u account
	e := a.db.QueryRow(`SELECT id,nick,email,password_hash,verified,created_at FROM nebula_users WHERE nick=? LIMIT 1`, strings.TrimSpace(in.Nick)).Scan(&u.ID, &u.Nick, &u.Email, &u.PasswordHash, &u.Verified, &u.CreatedAt)
	if e != nil || !passwordOK(in.Password, u.PasswordHash) {
		jsonReply(w, 401, map[string]string{"error": "Неверный никнейм или пароль"})
		return
	}
	if !u.Verified {
		jsonReply(w, 403, map[string]string{"error": "Сначала подтвердите email"})
		return
	}
	tok, e := randomToken(32)
	if e != nil {
		http.Error(w, "internal error", 500)
		return
	}
	expires := time.Now().Add(7 * 24 * time.Hour)
	_, e = a.db.Exec(`INSERT INTO nebula_sessions (token_hash,user_id,expires_at,created_at) VALUES (?,?,?,?)`, a.sessionHash(tok), u.ID, expires, time.Now().UTC())
	if e != nil {
		log.Printf("MySQL session insert failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "nebula_session", Value: tok, Path: "/", HttpOnly: true, Secure: a.secureCookie, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: 604800})
	jsonReply(w, 200, map[string]any{"nick": u.Nick, "email": u.Email})
}
func (a *authService) current(r *http.Request) (account, bool) {
	c, e := r.Cookie("nebula_session")
	if e != nil {
		return account{}, false
	}
	var u account
	e = a.db.QueryRow(`SELECT u.id,u.nick,u.email,u.password_hash,u.verified,u.created_at FROM nebula_sessions s JOIN nebula_users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>UTC_TIMESTAMP(6) LIMIT 1`, a.sessionHash(c.Value)).Scan(&u.ID, &u.Nick, &u.Email, &u.PasswordHash, &u.Verified, &u.CreatedAt)
	return u, e == nil
}
func (a *authService) me(w http.ResponseWriter, r *http.Request) {
	u, ok := a.current(r)
	if !ok {
		jsonReply(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	jsonReply(w, 200, map[string]any{"nick": u.Nick, "email": u.Email, "verified": u.Verified})
}
func (a *authService) logout(w http.ResponseWriter, r *http.Request) {
	if !a.requireSameOriginJSON(w, r) {
		return
	}
	if c, e := r.Cookie("nebula_session"); e == nil {
		_, _ = a.db.Exec(`DELETE FROM nebula_sessions WHERE token_hash=?`, a.sessionHash(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: "nebula_session", Value: "", Path: "/", HttpOnly: true, Secure: a.secureCookie, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	jsonReply(w, 200, map[string]string{"message": "ok"})
}
func (a *authService) verifyPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" || len(token) > 128 {
		http.Error(w, "Ссылка подтверждения недействительна.", http.StatusBadRequest)
		return
	}
	if _, err := base64.RawURLEncoding.DecodeString(token); err != nil {
		http.Error(w, "Ссылка подтверждения недействительна.", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Подтверждение Nebula</title><body style="margin:0;min-height:100vh;display:grid;place-items:center;background:#0a0e16;color:#edf2f8;font:16px Segoe UI,Arial,sans-serif"><main style="width:min(440px,calc(100%% - 40px));padding:32px;border:1px solid #26364b;border-radius:12px;background:#101722"><p style="color:#56aaff;font-weight:800;letter-spacing:3px">NEBULA</p><h1>Подтвердить email</h1><p style="color:#9aa7b8;line-height:1.7">Нажмите кнопку, чтобы завершить регистрацию. Ссылка действует пять минут.</p><form method="post" action="/verify"><input type="hidden" name="token" value="%s"><button style="width:100%%;padding:14px;border:0;border-radius:7px;background:#168cff;color:white;font-weight:700;font-size:14px;cursor:pointer">Подтвердить адрес</button></form></main></body></html>`, html.EscapeString(token))
}

func (a *authService) verify(w http.ResponseWriter, r *http.Request) {
	// Email verification is authorized by its single-use, high-entropy token.
	// Do not require Origin/Referer/Sec-Fetch-Site here: browsers and reverse
	// proxies may omit these headers on a form opened from an email link.
	// A cross-site form cannot read the token from the panel page, and the
	// token is consumed transactionally below, so origin-header checks only
	// break legitimate verification without adding meaningful protection.
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректный запрос подтверждения.", http.StatusBadRequest)
		return
	}
	token := r.PostForm.Get("token")
	if token == "" || len(token) > 128 {
		http.Error(w, "Ссылка подтверждения недействительна.", http.StatusBadRequest)
		return
	}
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e != nil {
		log.Printf("MySQL verification begin failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	defer tx.Rollback()
	var id, nick, email, ph string
	e = tx.QueryRowContext(r.Context(), `SELECT id,nick,email,password_hash FROM nebula_pending_registrations WHERE verify_hash=? AND expires_at>UTC_TIMESTAMP(6) LIMIT 1 FOR UPDATE`, hashToken(token)).Scan(&id, &nick, &email, &ph)
	if e == sql.ErrNoRows {
		http.Error(w, "Ссылка недействительна или истекла. На подтверждение даётся 5 минут.", 400)
		return
	}
	if e != nil {
		log.Printf("MySQL pending verification lookup failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	_, e = tx.ExecContext(r.Context(), `INSERT INTO nebula_users (id,nick,email,password_hash,verified,verify_hash,verify_expires,created_at) VALUES (?,?,?,?,TRUE,NULL,NULL,UTC_TIMESTAMP(6))`, id, nick, email, ph)
	if e != nil {
		if strings.Contains(strings.ToLower(e.Error()), "duplicate") {
			http.Error(w, "Никнейм или email уже занят. Обратитесь к администратору.", 409)
			return
		}
		log.Printf("MySQL permanent account creation failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	if _, e = tx.ExecContext(r.Context(), `DELETE FROM nebula_pending_registrations WHERE id=?`, id); e != nil {
		log.Printf("MySQL pending registration removal failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	if e = tx.Commit(); e != nil {
		log.Printf("MySQL verification commit failed: %v", e)
		http.Error(w, "internal error", 500)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *authService) cleanupPendingRegistrations() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.db.ExecContext(ctx, `DELETE FROM nebula_pending_registrations WHERE expires_at<=UTC_TIMESTAMP(6)`); err != nil {
		log.Printf("pending_registration_cleanup_failed error=%v", err)
	}
	if _, err := a.db.ExecContext(ctx, `DELETE FROM nebula_sessions WHERE expires_at<=UTC_TIMESTAMP(6)`); err != nil {
		log.Printf("expired_session_cleanup_failed error=%v", err)
	}
	// Clean rows left by previous releases; verified accounts are never deleted.
	if _, err := a.db.ExecContext(ctx, `DELETE FROM nebula_users WHERE verified=FALSE AND created_at<=DATE_SUB(UTC_TIMESTAMP(6), INTERVAL 5 MINUTE)`); err != nil {
		log.Printf("legacy_pending_cleanup_failed error=%v", err)
	}
}

func (a *authService) pendingRegistrationJanitor() {
	a.cleanupPendingRegistrations()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		a.cleanupPendingRegistrations()
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	defer r.Body.Close()
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	if e := d.Decode(&struct{}{}); e != io.EOF {
		return errors.New("extra JSON data")
	}
	return nil
}
func securityHeaders(next http.Handler) http.Handler {
	return siteSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	}))
}
