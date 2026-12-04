package httpapi

// The caller's friends list.
//
// It is additive to docs/CONTRACT-SKINS.md §6: no route above it changes, and a
// client that does not know these three answers keeps working exactly as it did.
// The list is the caller's own and is written only through this API, with the
// account's own bearer token: there is no route that writes somebody else's.
//
//   GET    /v1/friends        every player the caller follows
//   POST   /v1/friends        follow the Nebula Account that plays under {nick}
//   DELETE /v1/friends/{nick} stop following that player
//
// Every answer is the whole list, so the caller's window shows one document and
// never a value it has to reconcile with what it had.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/nebula-client/installer/skins/internal/store"
)

// friendJSON is one player of the list: the profile route's own identity, and
// the two facts the list shows. No token, no session id, no email.
type friendJSON struct {
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Mutual bool   `json:"mutual"`
	Online bool   `json:"online"`
	Since  string `json:"since"`
}

// friendsJSON is the body of all three answers: the caller's whole list.
type friendsJSON struct {
	Friends []friendJSON `json:"friends"`
}

// addFriendRequest is the body of POST /v1/friends.
type addFriendRequest struct {
	Nick string `json:"nick"`
}

// handleFriends answers GET and POST /v1/friends.
func (s *Server) handleFriends(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodPost {
		var request addFriendRequest
		if !decodeJSON(w, r, maxJSONBody, &request) {
			return
		}
		if _, err := s.db.Follow(r.Context(), auth.User.ID, request.Nick); err != nil {
			switch {
			case errors.Is(err, store.ErrOwnAccount):
				writeError(w, http.StatusBadRequest, "own_account",
					"that is your own account")
			case errors.Is(err, store.ErrNotFound):
				writeError(w, http.StatusNotFound, "not_found",
					"no Nebula Account plays under that name")
			default:
				s.fail(w, r, err)
			}
			return
		}
	}
	s.writeFriends(w, r, auth.User.ID, http.StatusOK)
}

// handleFriend answers DELETE /v1/friends/{nick}: the caller stops following one
// player. Only the caller's own row is removed, so this call cannot edit another
// player's list.
func (s *Server) handleFriend(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r, http.MethodDelete) {
		return
	}
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	nick := strings.TrimSpace(r.PathValue("nick"))
	if nick == "" {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"the path names no player to remove")
		return
	}
	if err := s.db.Unfollow(r.Context(), auth.User.ID, nick); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "that player is not in your list")
			return
		}
		s.fail(w, r, err)
		return
	}
	s.writeFriends(w, r, auth.User.ID, http.StatusOK)
}

// writeFriends reads the caller's list and answers it. A failure to read it is a
// 500 and never an empty list: a window that is told "no friends" when the
// database did not answer is a window that lies.
func (s *Server) writeFriends(w http.ResponseWriter, r *http.Request, userID int64, code int) {
	list, err := s.friendList(r.Context(), userID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, code, friendsJSON{Friends: list})
}

// friendList turns the store's rows into the body of §6's shapes.
func (s *Server) friendList(ctx context.Context, userID int64) ([]friendJSON, error) {
	friends, err := s.db.Friends(ctx, userID)
	if err != nil {
		return nil, err
	}
	list := make([]friendJSON, 0, len(friends))
	for _, friend := range friends {
		list = append(list, friendJSON{
			UUID:   friend.User.NebulaUUID.String(),
			Name:   friend.User.DisplayName,
			Mutual: friend.Mutual,
			Online: friend.Online,
			Since:  formatTime(friend.FollowedAt),
		})
	}
	return list, nil
}
