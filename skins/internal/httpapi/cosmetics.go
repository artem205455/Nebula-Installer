package httpapi

// The game's own contract: several players' cosmetics in one answer.
//
// It is the answer Nebula Client renders: the identity, the type, the skin with
// its model, the cape, and a version a client compares before it fetches an
// image again. No token is needed — a skin and a cape are public, as a profile
// is — and nothing the game sends is believed: a Nebula UUID it names is only a
// question, and an account it cannot name gets no answer.
//
// A Microsoft account is a Microsoft account: its cosmetics are Mojang's own, so
// this answer carries no Nebula skin and no Nebula cape for it, and carries the
// official addresses its owner's launcher recorded instead. The same is true of a
// type this service does not recognise — an unknown identity gets nothing from
// the catalog. The raw profile of /v1/users/{uuid} still shows what the account
// itself holds: the game is the place where the identities must not be mixed.

import (
	"net/http"
	"strconv"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/store"
)

// cosmeticsRequest is what the game asks for: the Nebula UUIDs it shows.
type cosmeticsRequest struct {
	NebulaUUIDs []string `json:"nebulaUuids"`
}

// cosmeticsPlayerJSON is one player's cosmetics.
type cosmeticsPlayerJSON struct {
	NebulaUUID  string    `json:"nebulaUuid"`
	AccountType string    `json:"accountType"`
	Name        string    `json:"name"`
	Skin        *skinJSON `json:"skin"`
	Cape        *capeJSON `json:"cape"`
	// OfficialSkin and OfficialCape are the Mojang addresses a Microsoft
	// account shows. They are absent for a Nebula Account, whose cosmetics
	// are the catalog's above: the two identities are never mixed.
	OfficialSkin string `json:"officialSkin,omitempty"`
	OfficialCape string `json:"officialCape,omitempty"`
	// Version changes when the skin or the cape changes, so a client that
	// holds it needs no new image.
	Version string `json:"version"`
}

// cosmeticsJSON is the body of POST /v1/cosmetics.
type cosmeticsJSON struct {
	Players []cosmeticsPlayerJSON `json:"players"`
}

// handleCosmetics answers POST /v1/cosmetics (§6.4, the game's own batch). It
// is the batch the contract documents beside the Minecraft one, and it is the
// one this mod asks for.
func (s *Server) handleCosmetics(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	// One batch is one request per address per minute, exactly as the
	// Minecraft lookup is: 64 UUIDs never fit the single read's budget.
	if !s.allow(w, "lookup-batch:"+s.ip(r), ruleLookupBatch, maxLookupUUIDs) {
		return
	}

	var request cosmeticsRequest
	if !decodeJSON(w, r, maxLookupBody, &request) {
		return
	}
	if len(request.NebulaUUIDs) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"nebulaUuids must hold at least one UUID")
		return
	}
	if len(request.NebulaUUIDs) > maxLookupUUIDs {
		writeError(w, http.StatusBadRequest, "too_many", "at most 64 UUIDs per request")
		return
	}

	unique := make([]id.UUID, 0, len(request.NebulaUUIDs))
	seen := map[id.UUID]bool{}
	for _, raw := range request.NebulaUUIDs {
		uuid, err := id.ParseUUID(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request",
				"every nebulaUuids entry must be a UUID")
			return
		}
		if seen[uuid] {
			continue
		}
		seen[uuid] = true
		unique = append(unique, uuid)
	}

	cosmetics, err := s.db.CosmeticsByNebula(r.Context(), unique)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	players := make([]cosmeticsPlayerJSON, 0, len(unique))
	for _, uuid := range unique {
		entry, found := cosmetics[uuid]
		if !found {
			continue
		}
		owner := entry.User.NebulaUUID.String()
		accountType := store.AccountTypeOf(entry.User.AccountType)
		player := cosmeticsPlayerJSON{
			NebulaUUID:  owner,
			AccountType: accountType,
			Name:        entry.User.DisplayName,
			Version:     cosmeticsVersion(entry),
		}
		// A Microsoft account shows Mojang's cosmetics, never this
		// service's: the two identities are not mixed in the game, and a
		// player in the other identity is drawn with the official
		// addresses its owner's launcher recorded.
		if accountType == store.AccountNebula {
			player.Skin = s.renderSkinPtr(owner, entry.Skin)
			player.Cape = s.renderCapePtr(entry.Cape)
		} else {
			player.OfficialSkin = entry.OfficialSkin
			player.OfficialCape = entry.OfficialCape
		}
		players = append(players, player)
	}

	w.Header().Set("Cache-Control", lookupCache)
	writeJSON(w, http.StatusOK, cosmeticsJSON{Players: players})
}

// cosmeticsVersion is what a client compares before it fetches an image again.
//
// The row's own timestamp is what a profile answer's ETag carries, and it counts
// whole seconds: two changes inside one second would be one value, and a client
// that holds it would keep the skin it already has. So the version names the
// entries this answer shows as well — a changed current skin and a changed
// current cape are changed ids, which is what the contract promises ("version
// changes when the skin or the cape changes"), and a profile that only changed
// its name is the timestamp alone.
func cosmeticsVersion(entry store.Cosmetics) string {
	version := strconv.FormatInt(entry.Version.UTC().UnixNano(), 36)
	if entry.Skin != nil {
		version += "." + strconv.FormatInt(entry.Skin.ID, 36)
	}
	if entry.Cape != nil {
		version += "." + strconv.FormatInt(entry.Cape.ID, 36)
	}
	return version
}
