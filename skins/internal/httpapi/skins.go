package httpapi

// The caller's own skin of docs/CONTRACT-SKINS.md §6.5 and §4: one PNG in,
// one current skin; the reset clears the pointer and leaves every file.
//
// The declared model is mandatory and is checked against the pixels, the body
// is bounded before it is read, and the Content-Type is checked before the
// bytes: a JPEG that claims image/png is refused by the signature, not by its
// header.

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/nebula-client/installer/skins/internal/skinfile"
	"github.com/nebula-client/installer/skins/internal/store"
)

// maxSkinBody is the largest upload body: one skin, and not one byte more.
const maxSkinBody = skinfile.MaxBytes

// skinUploadResponse is the body of POST /v1/me/skin (§6.5).
type skinUploadResponse struct {
	Skin    skinJSON `json:"skin"`
	Changed bool     `json:"changed"`
}

// skinResetResponse is the body of DELETE /v1/me/skin.
type skinResetResponse struct {
	Skin *skinJSON `json:"skin"`
}

// handleSkin carries both methods of one path, so the wrong method answers the
// contract's 405 with the two it serves.
func (s *Server) handleSkin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.uploadSkin(w, r)
	case http.MethodDelete:
		s.resetSkin(w, r)
	default:
		allowed(w, r, http.MethodPost, http.MethodDelete)
	}
}

// uploadSkin validates and stores one PNG, and makes it the current skin.
func (s *Server) uploadSkin(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	owner := strconv.FormatInt(auth.User.ID, 10)
	if !s.allow(w, "upload:"+owner, ruleUpload, 1) {
		return
	}
	if !s.allow(w, "upload-day:"+owner, ruleUploadDay, 1) {
		return
	}

	model := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("model")))
	if model != skinfile.ModelClassic && model != skinfile.ModelSlim {
		writeError(w, http.StatusBadRequest, "invalid_skin", "model must be classic or slim")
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

	image, err := skinfile.Validate(raw, model)
	if err != nil {
		switch {
		case errors.Is(err, skinfile.ErrTooLarge):
			writeError(w, http.StatusRequestEntityTooLarge, "too_large",
				"the PNG is larger than 65536 bytes")
		case errors.Is(err, skinfile.ErrSlim):
			writeError(w, http.StatusBadRequest, "slim_not_transparent",
				"a slim skin needs a transparent arm strip")
		default:
			writeError(w, http.StatusBadRequest, "invalid_skin",
				"the PNG is not 64×64 or 64×32")
		}
		return
	}

	if err := s.files.Save(image.PNG, image.SHA256); err != nil {
		s.fail(w, r, err)
		return
	}
	skin, changed, err := s.db.SetCurrentSkin(r.Context(), auth.User.ID, store.SkinUpload{
		SHA256: image.SHA256,
		Bytes:  len(image.PNG),
		Width:  image.Width,
		Height: image.Height,
		Model:  image.Model,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, skinUploadResponse{
		Skin:    s.renderSkin(auth.User.NebulaUUID.String(), skin),
		Changed: changed,
	})
}

// resetSkin clears the current skin (§4).
func (s *Server) resetSkin(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if _, err := s.db.DeleteCurrentSkin(r.Context(), auth.User.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, skinResetResponse{Skin: nil})
}

// readSkinBody reads a bounded body, and answers the 413 itself.
func readSkinBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSkinBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large",
				"the PNG is larger than 65536 bytes")
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "invalid_skin", "the body could not be read")
		return nil, false
	}
	return raw, true
}

// isPNG reports whether the declared Content-Type is image/png, with or without
// its parameters. It is a first refusal: the bytes are checked afterwards.
func isPNG(header string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, "image/png")
}
