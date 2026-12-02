package httpapi

// The cosmetics of one Minecraft profile, asked for by the name it plays under.
//
// It is the route the mod asks after the launcher named the profile a player
// chose: one name in, that account's skin and cape out, with the two absolute
// addresses of the PNG files. It is additive — every route of §6.4 keeps
// answering exactly as it did — and it is the only route that takes a name.
//
// A name is not an identity, so this route resolves one to the account that
// holds it and answers nothing when it cannot: an unknown name is a 404, and a
// name two accounts hold is a 409. Nothing is guessed, and no Minecraft UUID is
// believed from a caller.
//
// A Microsoft account is answered here, unlike in POST /v1/cosmetics: that
// route answers for the players a client merely sees, where Mojang's own
// cosmetics must not be replaced by this service's; this route answers for the
// profile the player chose to play, and that is the identity the catalog's skin
// and cape belong to. The two answers are separate on purpose, and neither
// changes the other.
//
// The answer is never held without a check: Cache-Control is no-cache and the
// body carries an ETag, so a skin changed in the Dashboard is drawn at the next
// round and a client that already holds it costs a 304 rather than a body.

import (
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/store"
)

const (
	// gameNickMax is the length of a Minecraft display name: letters, digits
	// and underscores, at most sixteen of them.
	gameNickMax = 16
	// gameCache makes every answer revalidate: a client may keep the body it
	// has, but it must ask before drawing it again (§8).
	gameCache = "no-cache"
)

// gameCosmeticsJSON is the body of GET /api/client/cosmetics.
//
// The four fields the game asks for are the contract's; the rest is what a
// client needs to check a file before a decoder reads it, and a client that
// does not know them simply fetches the two addresses. A skin or a cape the
// account does not show is absent rather than a null entry.
type gameCosmeticsJSON struct {
	// Nick is the Minecraft name the answer is about, as the account holds it.
	Nick string `json:"nick"`
	// AccountType is the identity the answer is about: 'nebula' means the two
	// images are this catalog's, and 'microsoft' means the two official
	// addresses below are the ones to draw.
	AccountType string `json:"account_type,omitempty"`
	// SkinURL and SkinSHA256 are the current skin: where the PNG is, and the
	// digest a client checks it against.
	SkinURL    string `json:"skin_url,omitempty"`
	SkinSHA256 string `json:"skin_sha256,omitempty"`
	SkinModel  string `json:"skin_model,omitempty"`
	// CapeURL and CapeSHA256 are the current cape of the catalog, and
	// CapeKind is the entry's own kind ('vanilla' or 'nebula').
	CapeURL    string `json:"cape_url,omitempty"`
	CapeSHA256 string `json:"cape_sha256,omitempty"`
	CapeKind   string `json:"cape_kind,omitempty"`
	// OfficialSkin and OfficialCape are the Mojang addresses a Microsoft
	// account recorded when its owner signed in. They are absent until then,
	// and a Nebula Account never carries them.
	OfficialSkin string `json:"official_skin,omitempty"`
	OfficialCape string `json:"official_cape,omitempty"`
	// Version changes when the skin or the cape changes, and it is the ETag
	// a client sends back.
	Version string `json:"version,omitempty"`
}

// handleGameCosmetics answers GET /api/client/cosmetics?nick=…
func (s *Server) handleGameCosmetics(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	// One profile is one read of the public budget: the mod asks for each
	// player it draws, and 120 a minute is a tab list with room to spare.
	if !s.allow(w, "game:"+s.ip(r), rulePublicRead, 1) {
		return
	}

	// One profile is asked for by its Nebula UUID or by its name, and the two
	// are not the same question: a name is held by one account of each
	// identity, so the caller that knows only a name says which identity it
	// means, and the caller that knows the UUID says nothing else.
	query := r.URL.Query()
	nick := strings.TrimSpace(query.Get("nick"))
	uuidText := strings.TrimSpace(query.Get("nebulaUuid"))
	kind := strings.ToLower(strings.TrimSpace(query.Get("type")))
	if uuidText == "" && !validNick(nick) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"nick must be a Minecraft name of 1 to 16 letters, digits or underscores")
		return
	}

	var entry store.Cosmetics
	var err error
	if uuidText != "" {
		uuid, parseErr := id.ParseUUID(uuidText)
		if parseErr != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "nebulaUuid must be a UUID")
			return
		}
		entry, err = s.db.CosmeticsByNebulaUUID(r.Context(), uuid)
	} else if kind == "" || kind == store.AccountMicrosoft {
		entry, err = s.db.CosmeticsByNick(r.Context(), nick)
	} else if kind == "nebula" {
		entry, err = s.db.CosmeticsByNamedNick(r.Context(), nick)
	} else {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"type is nebula or microsoft")
		return
	}
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "player_not_found",
				"no Nebula account plays under that name")
		case errors.Is(err, store.ErrAmbiguousNick):
			writeError(w, http.StatusConflict, "ambiguous_nick",
				"more than one Nebula account plays under that Minecraft name")
		default:
			s.fail(w, r, err)
		}
		return
	}

	owner := entry.User.NebulaUUID.String()
	body := gameCosmeticsJSON{
		Nick:        entry.User.DisplayName,
		AccountType: store.AccountTypeOf(entry.User.AccountType),
		Version:     cosmeticsVersion(entry),
	}
	if entry.Skin != nil {
		body.SkinURL = s.publicBaseURL + "/v1/users/" + owner + "/skin.png"
		body.SkinSHA256 = hex.EncodeToString(entry.Skin.SHA256[:])
		body.SkinModel = entry.Skin.Model
	}
	if entry.Cape != nil {
		body.CapeURL = s.publicBaseURL + "/v1/capes/" +
			strconv.FormatInt(entry.Cape.ID, 10) + "/image.png"
		body.CapeSHA256 = hex.EncodeToString(entry.Cape.SHA256[:])
		body.CapeKind = entry.Cape.Kind
	}
	// A Microsoft account's own skin and cape are Mojang's, and a player in
	// another identity has no other way to be shown them: the launcher records
	// them when its owner signs in, and they are absent until it does.
	body.OfficialSkin = entry.OfficialSkin
	body.OfficialCape = entry.OfficialCape

	etag := `"` + body.Version + `"`
	w.Header().Set("Cache-Control", gameCache)
	w.Header().Set("ETag", etag)
	if matchesETag(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

// validNick reports whether a value is a Minecraft display name.
//
// It is checked before a lookup so a statement never carries a name that is not
// one, and so a name of a shape this service does not store is refused rather
// than looked up: a trailing space or a character outside the alphabet is the
// caller's bug, and a 400 says so.
func validNick(nick string) bool {
	if nick == "" || len(nick) > gameNickMax {
		return false
	}
	for index := 0; index < len(nick); index++ {
		character := nick[index]
		letter := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		digit := character >= '0' && character <= '9'
		if !letter && !digit && character != '_' {
			return false
		}
	}
	return true
}
