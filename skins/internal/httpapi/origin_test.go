package httpapi

// The public base is part of the image origin both clients enforce: the
// launcher's address, the mod's fallback and the addresses this service
// renders must all name the same host and the same prefix. A mismatch here does
// not fail a request — the clients refuse to fetch the image at all, so a
// player sees no cosmetics and no error.
//
// The host is the product's main domain, and it is the default https port:
// Nebula Account, the Dashboard and every cosmetics read answer there, and the
// distribution host keeps the releases.

import (
	"net/url"
	"strings"
	"testing"

	skinsconfig "github.com/nebula-client/installer/skins/internal/config"
	"github.com/nebula-client/installer/skins/internal/store"
)

func TestPublicBaseIsTheMainDomainOrigin(t *testing.T) {
	base := skinsconfig.DefaultPublicBaseURL
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatalf("DefaultPublicBaseURL = %q: %v", base, err)
	}
	if parsed.Scheme != "https" {
		t.Errorf("the public base %q is not https", base)
	}
	if got := parsed.Hostname(); got != "nebula.xyz.ci" {
		t.Errorf("the public base %q names %q, want nebula.xyz.ci", base, got)
	}
	// The base names no port, which is the default https one: a port here
	// would be a second origin the clients refuse.
	if got := parsed.Port(); got != "" {
		t.Errorf("the public base %q names port %q, want the default https port", base, got)
	}
	if parsed.Path != "/api/skins" {
		t.Errorf("the public base %q does not carry /api/skins", base)
	}
}

func TestRenderedImageAddressesStayOnThePublicOrigin(t *testing.T) {
	base := strings.TrimRight(skinsconfig.DefaultPublicBaseURL, "/")
	server := &Server{publicBaseURL: base}
	skin := server.renderSkin("7c9e6679-7425-40de-944b-e07fc1f90ae7", store.Skin{})
	cape := server.renderCape(store.Cape{})

	wantSkin := base + "/v1/users/7c9e6679-7425-40de-944b-e07fc1f90ae7/skin.png"
	if skin.URL != wantSkin {
		t.Errorf("the skin address is %q, want %q", skin.URL, wantSkin)
	}
	wantCape := base + "/v1/capes/0/image.png"
	if cape.URL != wantCape {
		t.Errorf("the cape address is %q, want %q", cape.URL, wantCape)
	}
}
