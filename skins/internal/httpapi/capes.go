package httpapi

// The cape catalog: what a member chooses from, what an owner publishes, and
// what a profile shows.
//
// A cape is an entry of a catalog the owner fills, not a picture a member
// uploads: a member may choose an available entry and take it off, and every
// administrative call is decided here, on the server, from the owner list a
// deployment names — never from a role a client sends (§4).

import (
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/nebula-client/installer/skins/internal/skinfile"
	"github.com/nebula-client/installer/skins/internal/store"
)

// CapeCache is the cache of one cape file. It is not immutable, as a skin is:
// the owner may replace an entry's file, and the ETag is what proves whether
// the copy a client holds is current.
const capeCache = "public, max-age=60"

// capeSlugPattern is what a slug may be: the name a client sends back, and
// nothing that could become a path or a key.
var capeSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// capeJSON is one entry of the catalog.
type capeJSON struct {
	ID        int64  `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Available bool   `json:"available"`
	UpdatedAt string `json:"updatedAt"`
}

// capesJSON is the body of GET /v1/capes and GET /v1/admin/capes.
type capesJSON struct {
	Capes []capeJSON `json:"capes"`
}

// capeChoiceJSON is what one choice answers with: {"cape": {...}} or null.
type capeChoiceJSON struct {
	Cape *capeJSON `json:"cape"`
}

// capeChoiceRequest is what a member sends to choose an entry.
type capeChoiceRequest struct {
	CapeID int64 `json:"capeId"`
}

// capeUpdateRequest is what the owner sends to change one entry. A field that
// is absent keeps the value the catalog holds.
type capeUpdateRequest struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Available *bool  `json:"available"`
}

// renderCape turns one row into one catalog entry.
func (s *Server) renderCape(cape store.Cape) capeJSON {
	return capeJSON{
		ID:        cape.ID,
		Slug:      cape.Slug,
		Name:      cape.Name,
		Kind:      cape.Kind,
		URL:       s.publicBaseURL + "/v1/capes/" + strconv.FormatInt(cape.ID, 10) + "/image.png",
		SHA256:    hex.EncodeToString(cape.SHA256[:]),
		Width:     cape.Width,
		Height:    cape.Height,
		Available: cape.Available,
		UpdatedAt: formatTime(cape.UpdatedAt),
	}
}

// renderCapePtr renders a cape that may be absent, which is a null entry.
func (s *Server) renderCapePtr(cape *store.Cape) *capeJSON {
	if cape == nil {
		return nil
	}
	rendered := s.renderCape(*cape)
	return &rendered
}

// handleCapes answers GET /v1/capes: the catalog a member may choose from.
func (s *Server) handleCapes(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	if _, ok := s.authenticate(w, r); !ok {
		return
	}
	if !s.allow(w, "auth:"+s.ip(r), ruleAuth, 1) {
		return
	}

	capes, err := s.db.Capes(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]capeJSON, 0, len(capes))
	for _, cape := range capes {
		items = append(items, s.renderCape(cape))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, capesJSON{Capes: items})
}

// handleCapeImage answers GET /v1/capes/{id}/image.png. A cape is public, as a
// player's skin is: the mod shows another player's cape and holds no token.
func (s *Server) handleCapeImage(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet) {
		return
	}
	if !s.allow(w, "public:"+s.ip(r), rulePublicRead, 1) {
		return
	}
	capeID, ok := pathID(w, r)
	if !ok {
		return
	}
	cape, err := s.db.Cape(r.Context(), capeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "cape_not_found", "this cape is not in the catalog")
			return
		}
		s.fail(w, r, err)
		return
	}

	file, info, err := s.files.Open(cape.SHA256)
	if err != nil {
		// A row that names a file the disk does not have is this service's
		// own fault, and the caller is told nothing about the path.
		s.logger.Error("the cape file is missing", "cape", cape.ID, "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "the request could not be handled")
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", capeCache)
	w.Header().Set("ETag", etagOfDigest(cape.SHA256))
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// handleCapeChoice carries both methods of /v1/me/cape, so the wrong method
// answers the contract's 405 with the two it serves.
func (s *Server) handleCapeChoice(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.chooseCape(w, r)
	case http.MethodDelete:
		s.clearCape(w, r)
	default:
		allowed(w, r, http.MethodPost, http.MethodDelete)
	}
}

// chooseCape makes one available entry the caller's cape.
func (s *Server) chooseCape(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "choice:"+strconv.FormatInt(auth.User.ID, 10), ruleAuth, 1) {
		return
	}
	var request capeChoiceRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return
	}
	if request.CapeID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "capeId must be a catalog entry")
		return
	}

	cape, _, err := s.db.SetCurrentCape(r.Context(), auth.User.ID, request.CapeID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "cape_not_found", "this cape is not in the catalog")
		case errors.Is(err, store.ErrNotAvailable):
			writeError(w, http.StatusBadRequest, "cape_not_available",
				"the owner has taken this cape out of the catalog")
		default:
			s.fail(w, r, err)
		}
		return
	}
	rendered := s.renderCape(cape)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, capeChoiceJSON{Cape: &rendered})
}

// clearCape takes the caller's cape off.
func (s *Server) clearCape(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "choice:"+strconv.FormatInt(auth.User.ID, 10), ruleAuth, 1) {
		return
	}
	if err := s.db.ClearCurrentCape(r.Context(), auth.User.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, capeChoiceJSON{Cape: nil})
}

// handleAdminCapes carries both methods of /v1/admin/capes: the catalog the
// owner publishes, and the whole catalog the owner manages.
func (s *Server) handleAdminCapes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.adminListCapes(w, r)
	case http.MethodPost:
		s.adminCreateCape(w, r)
	default:
		allowed(w, r, http.MethodGet, http.MethodPost)
	}
}

// adminListCapes answers GET /v1/admin/capes: every entry, available or not.
func (s *Server) adminListCapes(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.owner(w, r); !ok {
		return
	}
	capes, err := s.db.AllCapes(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items := make([]capeJSON, 0, len(capes))
	for _, cape := range capes {
		items = append(items, s.renderCape(cape))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, capesJSON{Capes: items})
}

// adminCreateCape publishes one cape: the owner names it in the query and
// sends the PNG as the body, exactly as a skin upload does.
func (s *Server) adminCreateCape(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.owner(w, r)
	if !ok {
		return
	}
	if !s.allow(w, "catalog:"+strconv.FormatInt(auth.User.ID, 10), ruleUpload, 1) {
		return
	}

	slug := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("slug")))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	if !capeSlugPattern.MatchString(slug) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"slug must be 1 to 48 characters of a-z, 0-9 and -")
		return
	}
	if !validCapeName(name) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"name must be 1 to 48 characters without a control character")
		return
	}
	if kind != store.CapeVanilla && kind != store.CapeNebula {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind must be vanilla or nebula")
		return
	}
	if !isPNG(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type",
			"only image/png is accepted")
		return
	}
	raw, ok := readSkinBody(w, r)
	if !ok {
		return
	}
	image, err := skinfile.ValidateCape(raw)
	if err != nil {
		if errors.Is(err, skinfile.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large",
				"the PNG is larger than 65536 bytes")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_cape",
			"the PNG is not a 64x32 cape texture")
		return
	}
	if err := s.files.Save(image.PNG, image.SHA256); err != nil {
		s.fail(w, r, err)
		return
	}

	cape, err := s.db.CreateCape(r.Context(), store.CapeUpload{
		Slug:   slug,
		Name:   name,
		Kind:   kind,
		SHA256: image.SHA256,
		Bytes:  len(image.PNG),
		Width:  image.Width,
		Height: image.Height,
	})
	if err != nil {
		if errors.Is(err, store.ErrAlreadyExists) {
			writeError(w, http.StatusConflict, "cape_exists",
				"the catalog already holds a cape with that slug")
			return
		}
		s.fail(w, r, err)
		return
	}
	rendered := s.renderCape(cape)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, capeChoiceJSON{Cape: &rendered})
}

// handleAdminCape carries both methods of /v1/admin/capes/{id}: the owner
// changes the metadata of one entry, or takes it out of the catalog.
func (s *Server) handleAdminCape(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPatch:
		s.adminUpdateCape(w, r)
	case http.MethodDelete:
		s.adminDeleteCape(w, r)
	default:
		allowed(w, r, http.MethodPatch, http.MethodDelete)
	}
}

// adminUpdateCape changes the name, the kind and the availability of one entry.
func (s *Server) adminUpdateCape(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.owner(w, r); !ok {
		return
	}
	capeID, ok := pathID(w, r)
	if !ok {
		return
	}
	current, err := s.db.Cape(r.Context(), capeID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "cape_not_found", "this cape is not in the catalog")
			return
		}
		s.fail(w, r, err)
		return
	}

	var request capeUpdateRequest
	if !decodeJSON(w, r, maxJSONBody, &request) {
		return
	}
	name := strings.TrimSpace(request.Name)
	if name == "" {
		name = current.Name
	}
	if !validCapeName(name) {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"name must be 1 to 48 characters without a control character")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(request.Kind))
	if kind == "" {
		kind = current.Kind
	}
	if kind != store.CapeVanilla && kind != store.CapeNebula {
		writeError(w, http.StatusBadRequest, "invalid_request", "kind must be vanilla or nebula")
		return
	}
	available := current.Available
	if request.Available != nil {
		available = *request.Available
	}

	updated, err := s.db.UpdateCape(r.Context(), capeID, name, kind, available)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "cape_not_found", "this cape is not in the catalog")
			return
		}
		s.fail(w, r, err)
		return
	}
	rendered := s.renderCape(updated)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, capeChoiceJSON{Cape: &rendered})
}

// adminDeleteCape removes one entry from the catalog, and clears it from every
// user who chose it.
func (s *Server) adminDeleteCape(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.owner(w, r); !ok {
		return
	}
	capeID, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteCape(r.Context(), capeID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "cape_not_found", "this cape is not in the catalog")
			return
		}
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// owner authenticates a request and proves the caller is the catalog's owner.
//
// The role is decided here, from the owner list this deployment names: a role
// a client sends, in a header or in the window, is never read, and an instance
// that names no owner accepts no administrative call at all.
func (s *Server) owner(w http.ResponseWriter, r *http.Request) (store.Auth, bool) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return store.Auth{}, false
	}
	if !s.mayAdmin(auth.User) {
		writeError(w, http.StatusForbidden, "forbidden",
			"this call belongs to the catalog's owner")
		return store.Auth{}, false
	}
	return auth, true
}

// mayAdmin reports whether one user owns the catalog.
func (s *Server) mayAdmin(user store.User) bool {
	if len(s.owners) == 0 {
		return false
	}
	uuid := user.NebulaUUID.String()
	for _, owner := range s.owners {
		if strings.EqualFold(strings.TrimSpace(owner), uuid) {
			return true
		}
	}
	return false
}

// normalizeOwners writes the owner list the way a stored UUID is written, so a
// comparison never depends on the case of a deployment's value.
func normalizeOwners(owners []string) []string {
	out := make([]string, 0, len(owners))
	for _, owner := range owners {
		owner = strings.ToLower(strings.TrimSpace(owner))
		if owner != "" {
			out = append(out, owner)
		}
	}
	return out
}

// validCapeName is what a display name may be: one to forty-eight characters,
// none of them a control character.
func validCapeName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 48 {
		return false
	}
	for _, char := range name {
		if unicode.IsControl(char) {
			return false
		}
	}
	return true
}

// pathID reads the {id} segment of a catalog route, and answers the 400 itself.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "id is not a catalog entry")
		return 0, false
	}
	return id, true
}
