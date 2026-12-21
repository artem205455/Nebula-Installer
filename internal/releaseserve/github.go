package releaseserve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/netroute"
)

// maxAPIResponse caps a GitHub API answer. A release with many assets is a few
// kilobytes; 4 MiB is already absurd and keeps a hostile or broken answer from
// exhausting memory.
const maxAPIResponse = 4 << 20

// apiVersion pins the GitHub API version the server speaks.
const apiVersion = "2022-11-28"

// Asset is one file attached to a release, as GitHub describes it.
type Asset struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
}

// release is the part of GitHub's release document the server needs.
type release struct {
	TagName    string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}

// GitHub talks to the release API with a personal access token that never
// leaves this process.
type GitHub struct {
	api     string
	token   string
	agent   string
	apiHTTP *http.Client
	// streamHTTP deliberately has no total timeout: a package download lasts
	// as long as the player's line needs. Dial, TLS and header timeouts still
	// apply, and the request's context cancels the transfer if the client goes
	// away.
	streamHTTP *http.Client
}

// NewGitHub builds the client pair. Both clients come from the one outbound rule
// (internal/netroute), so a deployment that runs its distribution behind Tor
// follows the same mode as every other request of the product, and no second
// transport of this server's own can bypass it.
func NewGitHub(apiBase, token, version string) *GitHub {
	agent := "nebula-server/" + version
	// The pool is this server's own, because GitHub throttles by connection;
	// the route is the product's.
	streamTransport := netroute.Transport()
	streamTransport.MaxIdleConns = 64
	streamTransport.MaxIdleConnsPerHost = 16
	streamTransport.MaxConnsPerHost = 0
	streamTransport.IdleConnTimeout = 90 * time.Second
	streamTransport.TLSHandshakeTimeout = 10 * time.Second
	return &GitHub{
		api:   strings.TrimRight(apiBase, "/"),
		token: strings.TrimSpace(token),
		agent: agent,
		apiHTTP: &http.Client{
			Timeout:   30 * time.Second,
			Transport: streamTransport,
		},
		streamHTTP: &http.Client{Transport: streamTransport},
	}
}

// Resolve finds one asset in a release tag. Every failure is an *Error with a
// code the caller can map to a status.
//
// Names are compared through canonicalName: a published name can carry an
// invisible character that the request cannot, and byte equality would then make
// a release that looks correct on screen unreachable. The fixups that caused are
// returned with both the asset and the error, so the caller can report exactly
// which published name has to be renamed — matching tolerates the character, it
// does not approve of it.
func (g *GitHub) Resolve(ctx context.Context, repo, tag, name string) (*Asset, []NameFixup, error) {
	if g.token == "" {
		return nil, nil, newError(CodeNotConfigured,
			"GITHUB_TOKEN is not set, so the private release repositories cannot be read", nil)
	}
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", g.api, strings.Trim(repo, "/"), url.PathEscape(tag))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, newError(CodeGitHubError, "cannot build the release request", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", g.agent)
	req.Header.Set("Authorization", "Bearer "+g.token)

	resp, err := g.apiHTTP.Do(req)
	if err != nil {
		return nil, nil, newError(CodeGitHubUnreachable, "cannot reach the GitHub API", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, nil, newError(CodeNotFound,
			fmt.Sprintf("there is no release %q in %s; the stable tag the server reads is %q",
				tag, repo, tag), nil)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, nil, githubAuthError(resp, repo)
	default:
		return nil, nil, newError(CodeGitHubError,
			fmt.Sprintf("GitHub answered HTTP %d for %s@%s", resp.StatusCode, repo, tag), nil)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse+1))
	if err != nil {
		return nil, nil, newError(CodeGitHubUnreachable, "the GitHub release answer was cut short", err)
	}
	if len(body) > maxAPIResponse {
		return nil, nil, newError(CodeGitHubError, "the GitHub release answer is larger than 4 MiB", nil)
	}
	var rel release
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, nil, newError(CodeGitHubError, "the GitHub release answer is not valid JSON", err)
	}
	if rel.Draft {
		return nil, nil, newError(CodeNotFound,
			fmt.Sprintf("release %q in %s is still a draft, so it is not published yet", tag, repo), nil)
	}
	if strings.TrimSpace(rel.TagName) != "" && !strings.EqualFold(rel.TagName, tag) {
		return nil, nil, newError(CodeNotFound, fmt.Sprintf(
			"%s answers tag %q, but the server asked for %q", repo, rel.TagName, tag), nil)
	}

	names := make([]string, 0, len(rel.Assets))
	fixups := make([]NameFixup, 0, 0)
	for i := range rel.Assets {
		asset := rel.Assets[i]
		names = append(names, asset.Name)
		cleaned, removed := canonicalName(asset.Name)
		if len(removed) > 0 {
			fixups = append(fixups, NameFixup{Published: asset.Name, Cleaned: cleaned, Removed: removed})
		}
		if cleaned != name {
			continue
		}
		if strings.TrimSpace(asset.URL) == "" {
			return nil, fixups, newError(CodeGitHubError,
				fmt.Sprintf("asset %s has no API URL", quoteName(asset.Name)), nil)
		}
		return &asset, fixups, nil
	}
	return nil, fixups, newError(CodeNotFound,
		assetMissingDetail(tag, repo, name, names, fixups), nil)
}

// assetMissingDetail names what the release does have, escaped so an invisible
// character becomes visible, and says which published names had to be cleaned.
func assetMissingDetail(tag, repo, wanted string, names []string, fixups []NameFixup) string {
	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, quoteName(name))
	}
	detail := fmt.Sprintf("release %q in %s has no asset %s (it publishes: %s)",
		tag, repo, quoteName(wanted), strings.Join(quoted, ", "))
	if len(fixups) > 0 {
		parts := make([]string, 0, len(fixups))
		for _, fixup := range fixups {
			parts = append(parts, fmt.Sprintf("%s reads as %s after removing %s",
				quoteName(fixup.Published), quoteName(fixup.Cleaned), describeRemoved(fixup.Removed)))
		}
		detail += "; published names were compared after removing invisible characters: " +
			strings.Join(parts, ", ")
	}
	return detail
}

// Open starts an asset download. The asset API answers with a redirect to a
// pre-signed storage URL, which Go follows; the token is dropped on the
// cross-host redirect by net/http itself, so it is only ever sent to GitHub.
func (g *GitHub) Open(ctx context.Context, assetURL, rangeHeader string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return nil, newError(CodeGitHubError, "cannot build the asset request", err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", g.agent)
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	if strings.TrimSpace(rangeHeader) != "" {
		req.Header.Set("Range", strings.TrimSpace(rangeHeader))
	}
	resp, err := g.streamHTTP.Do(req)
	if err != nil {
		return nil, newError(CodeGitHubUnreachable, "the asset download could not be started", err)
	}
	return resp, nil
}

// githubAuthError turns a 401/403 into the right code, distinguishing an
// exhausted rate limit from a token that cannot see the repository.
func githubAuthError(resp *http.Response, repo string) error {
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		reset := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset"))
		when := ""
		if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil && seconds > 0 {
			when = " until " + time.Unix(seconds, 0).UTC().Format(time.RFC3339)
		}
		return newError(CodeGitHubRateLimited,
			"the GitHub token's rate limit is exhausted"+when, nil)
	}
	return newError(CodeGitHubAuth,
		fmt.Sprintf("GitHub refused the token for %s (HTTP %d): check that it can read this private repository",
			repo, resp.StatusCode), nil)
}
