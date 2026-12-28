package mcpserver

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
)

// RequireBearerToken calls next only for requests that present, in the
// Authorization header, either token or an access token that validOAuth accepts.
// An empty token means MCP is disabled, so every request gets a 404. A nil
// validOAuth means only token is accepted. Tokens in the query string are never
// accepted, because URLs end up in proxy logs and browser history.
//
// metadataURL, if set, is advertised on 401s so that clients can discover how to
// sign in (RFC 9728).
func RequireBearerToken(token, metadataURL string, validOAuth func(context.Context, string) bool, next http.Handler) http.Handler {
	if token == "" {
		return http.NotFoundHandler()
	}
	want := []byte(token)
	challenge := "Bearer"
	if metadataURL != "" {
		challenge = `Bearer resource_metadata="` + metadataURL + `"`
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		ok := strings.EqualFold(scheme, "Bearer") && got != "" &&
			(subtle.ConstantTimeCompare([]byte(got), want) == 1 ||
				validOAuth != nil && validOAuth(r.Context(), got))
		if !ok {
			w.Header().Set("WWW-Authenticate", challenge)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
