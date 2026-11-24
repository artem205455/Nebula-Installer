package httpapi

// The public reads of docs/CONTRACT-SKINS.md §6.4 and §2.4: a profile, a skin
// file, one Minecraft lookup and a batch of them.
//
// None of them needs a token: the mod holds no secret and answers for the
// players it can see. Each one is rate-limited by the peer address, none
// answers another user's token, name history or email, and the batch is capped
// at 64 UUIDs.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/nebula-client/installer/skins/internal/id"
	"github.com/nebula-client/installer/skins/internal/store"
)

const (
	// maxLookupBody is the largest body of the batch lookup.
	maxLookupBody = 16 << 10
	// maxLookupUUIDs is the cap of §6.4: a busy server's tab list fits.
	maxLookupUUIDs = 64
	// skinCache is the cache of a skin file: one digest is one file for ever
	// (§8).
	skinCache = "public, max-age=31536000, immutable"
	// profileCache is the cache of one profile (§8).
	profileCache = "public, max-age=60"
	// lookupCache is the cache of one lookup (§8).
	lookupCache = "public, max-age=300"
)

// lookupBatchRequest is the body of POST /v1/lookup/minecraft.
type lookupBatchRequest struct {
	MinecraftUUIDs []string `json:"minecraftUuids"`
}

// lookupBatchResponse is the answer of POST /v1/lookup/minecraft.
type lookupBatchResponse struct {
	Results []lookupResultJSON `json:"results"`
}

// handleProfile answers GET /v1/users/{uuid} (§6.4).
func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	if !s.allow(w, "public:"+s.ip(r), rulePublicRead, 1) {
		return
	}
	uuid, ok := pathUUID(w, r)
	if !ok {
		return
	}

	user, err := s.db.UserByNebulaUUID(r.Context(), uuid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user_not_found", "no Nebula user with that UUID")
			return
		}
		s.fail(w, r, err)
		return
	}

	etag := etagOfTime(user.UpdatedAt)
	w.Header().Set("Cache-Control", profileCache)
	w.Header().Set("ETag", etag)
	if matchesETag(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, s.profile(r.Context(), user))
}

// handleSkinPNG delivers the current skin of one user (§6.4).
func (s *Server) handleSkinPNG(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	if !s.allow(w, "public:"+s.ip(r), rulePublicRead, 1) {
		return
	}
	uuid, ok := pathUUID(w, r)
	if !ok {
		return
	}

	user, err := s.db.UserByNebulaUUID(r.Context(), uuid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user_not_found", "no Nebula user with that UUID")
			return
		}
		s.fail(w, r, err)
		return
	}
	skin, err := s.db.CurrentSkin(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "skin_not_found", "this user has no skin")
			return
		}
		s.fail(w, r, err)
		return
	}

	file, info, err := s.files.Open(skin.SHA256)
	if err != nil {
		// A row that names a file the disk does not have is this service's
		// own fault, and the caller is told nothing about the path.
		s.logger.Error("the skin file is missing", "user", user.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "the request could not be handled")
		return
	}
	defer file.Close()

	// ServeContent sets the length, answers If-None-Match with the ETag below
	// and a 304, and streams the file instead of reading it into memory.
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", skinCache)
	w.Header().Set("ETag", etagOfDigest(skin.SHA256))
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// handleLookupOne answers GET /v1/lookup/minecraft/{uuid} (§2.4).
func (s *Server) handleLookupOne(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	if !s.allow(w, "lookup:"+s.ip(r), ruleLookup, 1) {
		return
	}
	uuid, ok := pathUUID(w, r)
	if !ok {
		return
	}

	profiles, err := s.db.LinkedProfiles(r.Context(), []id.UUID{uuid})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	profile, found := profiles[uuid]
	if !found {
		writeError(w, http.StatusNotFound, "not_linked",
			"this Minecraft account has no Nebula profile")
		return
	}
	nebula := profile.User.NebulaUUID.String()
	w.Header().Set("Cache-Control", lookupCache)
	writeJSON(w, http.StatusOK, lookupOneJSON{
		NebulaUUID: nebula,
		Skin:       s.renderSkinPtr(nebula, profile.Skin),
	})
}

// handleLookupBatch answers POST /v1/lookup/minecraft (§2.4).
//
// The results follow the request, one entry per distinct UUID, and a UUID that
// is not linked is simply absent: that is the partial answer of a tab list with
// a player who has no Nebula profile.
func (s *Server) handleLookupBatch(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodPost) {
		return
	}
	// One batch is one request per address per minute (§5), however many
	// UUIDs it holds: 64 lookups never fit the budget of 60, so the batch
	// spends its own and the single lookup keeps its 60.
	if !s.allow(w, "lookup-batch:"+s.ip(r), ruleLookupBatch, maxLookupUUIDs) {
		return
	}

	var request lookupBatchRequest
	if !decodeJSON(w, r, maxLookupBody, &request) {
		return
	}
	if len(request.MinecraftUUIDs) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"minecraftUuids must hold at least one UUID")
		return
	}
	if len(request.MinecraftUUIDs) > maxLookupUUIDs {
		writeError(w, http.StatusBadRequest, "too_many", "at most 64 UUIDs per request")
		return
	}

	unique := make([]id.UUID, 0, len(request.MinecraftUUIDs))
	seen := map[id.UUID]bool{}
	for _, raw := range request.MinecraftUUIDs {
		uuid, err := id.ParseUUID(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request",
				"every minecraftUuids entry must be a UUID")
			return
		}
		if seen[uuid] {
			continue
		}
		seen[uuid] = true
		unique = append(unique, uuid)
	}

	profiles, err := s.db.LinkedProfiles(r.Context(), unique)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	results := make([]lookupResultJSON, 0, len(unique))
	for _, uuid := range unique {
		profile, found := profiles[uuid]
		if !found {
			continue
		}
		nebula := profile.User.NebulaUUID.String()
		results = append(results, lookupResultJSON{
			MinecraftUUID: uuid.String(),
			NebulaUUID:    nebula,
			Skin:          s.renderSkinPtr(nebula, profile.Skin),
		})
	}

	w.Header().Set("Cache-Control", lookupCache)
	writeJSON(w, http.StatusOK, lookupBatchResponse{Results: results})
}

// pathUUID reads the {uuid} segment of a route, and answers the 400 itself.
func pathUUID(w http.ResponseWriter, r *http.Request) (id.UUID, bool) {
	raw := strings.TrimSpace(r.PathValue("uuid"))
	uuid, err := id.ParseUUID(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "uuid is not a UUID")
		return id.UUID{}, false
	}
	return uuid, true
}
