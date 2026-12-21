package httpapi

// The JSON shapes of docs/CONTRACT-SKINS.md §6.4 and §6.5, and what turns one
// row into one of them.
//
// A shape carries what the contract names and nothing else: no token, no session
// identifier, no email, no internal id.

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nebula-client/installer/skins/internal/store"
)

// skinJSON is the skin of §6.4.
type skinJSON struct {
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Model     string `json:"model"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	UpdatedAt string `json:"updatedAt"`
}

// profileJSON is the public profile of §6.4, and the user of §6.5.
type profileJSON struct {
	UUID        string    `json:"uuid"`
	Name        string    `json:"name"`
	AccountType string    `json:"accountType"`
	Skin        *skinJSON `json:"skin"`
	// Cape is the catalog entry this user shows, or null. It is an entry of
	// the owner's catalog and never a file the user uploaded: a cape is not a
	// member's own picture (§4).
	Cape *capeJSON `json:"cape"`
}

// lookupOneJSON is the body of GET /v1/lookup/minecraft/{uuid}.
type lookupOneJSON struct {
	NebulaUUID string    `json:"nebulaUuid"`
	Skin       *skinJSON `json:"skin"`
}

// lookupResultJSON is one entry of POST /v1/lookup/minecraft.
type lookupResultJSON struct {
	MinecraftUUID string    `json:"minecraftUuid"`
	NebulaUUID    string    `json:"nebulaUuid"`
	Skin          *skinJSON `json:"skin"`
}

// tokensJSON is the pair §6.3 and §6.5 answer with.
type tokensJSON struct {
	Access    string `json:"access"`
	Refresh   string `json:"refresh"`
	ExpiresIn int    `json:"expiresIn"`
}

// profile reads a user and the cosmetics that user shows.
func (s *Server) profile(ctx context.Context, user store.User) profileJSON {
	profile := profileJSON{
		UUID:        user.NebulaUUID.String(),
		Name:        user.DisplayName,
		AccountType: store.AccountTypeOf(user.AccountType),
	}
	// A cape is an entry of the owner's catalog, and it is shown only while
	// the owner keeps it available: an entry that was taken out is not a cape
	// this user shows.
	if cape, err := s.db.CurrentCape(ctx, user.ID); err == nil {
		rendered := s.renderCape(cape)
		profile.Cape = &rendered
	} else if !errors.Is(err, store.ErrNotFound) {
		// A public profile is not failed by its cape: the answer says there
		// is none, and the log says why.
		s.logger.Error("reading the current cape", "user", user.ID, "error", err)
	}
	skin, err := s.db.CurrentSkin(ctx, user.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			// A public profile is not failed by its skin: the answer says
			// there is none, and the log says why.
			s.logger.Error("reading the current skin", "user", user.ID, "error", err)
		}
		return profile
	}
	current := s.renderSkin(user.NebulaUUID.String(), skin)
	profile.Skin = &current
	return profile
}

// renderSkin turns one row into the skin §6.4 describes.
func (s *Server) renderSkin(owner string, skin store.Skin) skinJSON {
	return skinJSON{
		URL:       s.publicBaseURL + "/v1/users/" + owner + "/skin.png",
		SHA256:    hex.EncodeToString(skin.SHA256[:]),
		Model:     skin.Model,
		Width:     skin.Width,
		Height:    skin.Height,
		UpdatedAt: formatTime(skin.CreatedAt),
	}
}

// renderSkinPtr renders a skin that may be absent, which the lookup answers
// with a null skin rather than no body.
func (s *Server) renderSkinPtr(owner string, skin *store.Skin) *skinJSON {
	if skin == nil {
		return nil
	}
	rendered := s.renderSkin(owner, *skin)
	return &rendered
}

// etagOfTime builds a strong ETag from one timestamp, for the profile cache of
// §8.
func etagOfTime(t time.Time) string {
	return `"` + strconv.FormatInt(t.UTC().UnixNano(), 16) + `"`
}

// etagOfDigest builds the ETag of a skin file, which is its digest (§8).
func etagOfDigest(sum [32]byte) string {
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// matchesETag reports whether a request already holds this representation,
// including when it sends the identical ETag as a weak one.
func matchesETag(r *http.Request, etag string) bool {
	header := strings.TrimSpace(r.Header.Get("If-None-Match"))
	if header == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}
