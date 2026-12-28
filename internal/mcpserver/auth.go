package mcpserver

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// RequireBearerToken calls next only for requests that present token in the
// Authorization header. An empty token means MCP is disabled, so every request
// gets a 404. Tokens in the query string are never accepted, because URLs end up
// in proxy logs and browser history.
func RequireBearerToken(token string, next http.Handler) http.Handler {
	if token == "" {
		return http.NotFoundHandler()
	}
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
