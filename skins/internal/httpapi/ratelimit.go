package httpapi

// The rates of docs/CONTRACT-SKINS.md §5, and the one place that answers 429.
//
// The key of a rule is either the caller's address or the user's row id, and
// the rule's name keeps two budgets of one key apart. The address comes from
// the peer of the connection, and from a forwarded header only when that peer
// is a configured proxy: a header a client writes on its own is never read, so
// it cannot choose the window it is counted in (§9.8).

import (
	"net/http"
	"strconv"
	"time"

	"github.com/nebula-client/installer/skins/internal/ratelimit"
)

var (
	// rulePublicRead is the public profile, the skin file and the lookup of
	// §5: 120 per minute per address.
	rulePublicRead = ratelimit.Limit{Name: "public", Count: 120, Window: time.Minute, Message: "120 public reads per minute"}
	// ruleLookup is a single Minecraft lookup: 60 per minute per address.
	ruleLookup = ratelimit.Limit{Name: "lookup", Count: 60, Window: time.Minute, Message: "60 lookups per minute"}
	// ruleLookupBatch is a batch: one per minute per address, whatever its
	// size, and at most 64 UUIDs in it.
	//
	// §5 says "lookup 60/min per IP; batch counts as 64", which cannot both
	// hold: a batch of 64 never fits a budget of 60, so every batch would be
	// refused. The batch therefore has its own rule of one a minute, which is
	// the 64 of that sentence spent at once, and the rule is written down in
	// docs/CONTRACT-SKINS.md.
	ruleLookupBatch = ratelimit.Limit{
		Name:    "lookup-batch",
		Count:   64,
		Window:  time.Minute,
		Message: "one batch per minute (a batch counts as 64 lookups)",
	}
	// ruleAuth is the start, the poll, the confirmation and the refresh: 20
	// per second per address.
	ruleAuth = ratelimit.Limit{Name: "auth", Count: 20, Window: time.Second, Message: "20 requests per second"}
	// ruleUpload is one upload per minute per user.
	ruleUpload = ratelimit.Limit{Name: "upload", Count: 1, Window: time.Minute, Message: "1 upload per minute"}
	// ruleUploadDay is twenty uploads per day per user.
	ruleUploadDay = ratelimit.Limit{Name: "upload-day", Count: 20, Window: 24 * time.Hour, Message: "20 uploads per day"}
)

// allow spends one rule for one key, and answers the 429 itself when it
// refuses: the code, the sentence and the Retry-After of §5.
func (s *Server) allow(w http.ResponseWriter, key string, rule ratelimit.Limit, cost int) bool {
	permitted, wait := s.limits.Allow(key, rule, cost)
	if permitted {
		return true
	}
	// Retry-After is whole seconds and never zero, so a caller that obeys it
	// does not come back inside the window it just left.
	seconds := int(wait / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusTooManyRequests, errorBody{
		Error:      "rate_limited",
		Message:    rule.Describe(),
		RetryAfter: seconds,
	})
	return false
}
