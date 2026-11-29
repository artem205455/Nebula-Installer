package releaseserve

import (
	"errors"
	"fmt"
	"net/http"
)

// Error codes the server returns in JSON bodies and in the X-Nebula-Error
// header. They are stable strings: a client or a monitoring check can match on
// them without parsing prose.
const (
	// CodeNotConfigured means the server has no GitHub token and therefore
	// cannot read the private release repositories.
	CodeNotConfigured = "server_not_configured"
	// CodeNotFound means the route, the asset name or the release is unknown.
	CodeNotFound = "not_published"
	// CodeNotServed means the component exists but this instance does not serve
	// it: the launcher and the client run as separate processes on separate
	// ports, and neither answers for the other.
	CodeNotServed = "component_not_served"
	// CodeGitHubAuth means GitHub refused the token (401/403).
	CodeGitHubAuth = "github_auth"
	// CodeGitHubRateLimited means the token's rate limit is exhausted.
	CodeGitHubRateLimited = "github_rate_limited"
	// CodeGitHubUnreachable means the connection to GitHub failed or timed out.
	CodeGitHubUnreachable = "github_unreachable"
	// CodeGitHubError means GitHub answered something unexpected.
	CodeGitHubError = "github_error"
	// CodeManifestInvalid means the published manifest is not usable JSON.
	CodeManifestInvalid = "manifest_invalid"
	// CodeManifestComponent means the manifest served at a route describes the
	// other component — a misconfiguration that would install the wrong thing.
	CodeManifestComponent = "manifest_component"
	// CodeManifestURL means the signed package URL does not point at this
	// server, so a client would download from somewhere the server cannot vouch
	// for. Only fatal when STRICT_MANIFEST_URL is set.
	CodeManifestURL = "manifest_url_mismatch"
	// CodeUpstream means the asset stream failed after the headers were sent.
	CodeUpstream = "upstream_failed"
	// CodeSkinsNotConfigured means SKINS_URL is not set: the Nebula Skins API
	// is not placed behind this server, and the prefix says so instead of
	// answering a connection error nobody can explain.
	CodeSkinsNotConfigured = "skins_not_configured"
	// CodeSkinsUnavailable means the Nebula Skins service did not answer: the
	// request reached this server, and the service behind it refused, failed or
	// timed out.
	CodeSkinsUnavailable = "skins_unavailable"
	// CodeMethodNotAllowed means a method that the Skins API does not use was
	// sent to its prefix. It is refused here, before the service sees it, so a
	// method that the mux did not register for the prefix cannot reach the
	// service through another route.
	CodeMethodNotAllowed = "method_not_allowed"
)

// Error is an HTTP error with a stable code and a message safe to return to a
// client. Detail never contains the GitHub token or raw upstream bodies.
type Error struct {
	Code   string
	Status int
	Detail string
	Err    error
}

// Error implements error.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Detail, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Detail)
}

// Unwrap exposes the underlying cause to errors.Is/As.
func (e *Error) Unwrap() error { return e.Err }

// newError builds an Error with a status for a code.
func newError(code, detail string, err error) *Error {
	return &Error{Code: code, Status: statusFor(code), Detail: detail, Err: err}
}

// statusFor is the single place where a code becomes an HTTP status.
func statusFor(code string) int {
	switch code {
	case CodeNotConfigured, CodeSkinsNotConfigured:
		return http.StatusServiceUnavailable
	case CodeNotFound, CodeNotServed:
		return http.StatusNotFound
	case CodeMethodNotAllowed:
		return http.StatusMethodNotAllowed
	case CodeGitHubUnreachable:
		return http.StatusGatewayTimeout
	case CodeGitHubAuth, CodeGitHubRateLimited, CodeGitHubError,
		CodeManifestInvalid, CodeManifestComponent, CodeManifestURL, CodeUpstream,
		CodeSkinsUnavailable:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

// asError normalises anything the handlers return into an *Error.
func asError(err error) *Error {
	if err == nil {
		return newError(CodeUpstream, "unknown failure", nil)
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return newError(CodeUpstream, "unexpected failure", err)
}
