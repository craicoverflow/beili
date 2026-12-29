package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/craicoverflow/beili/internal/config"
)

// ResourceMetadataPath serves the OAuth protected resource metadata (RFC 9728).
const ResourceMetadataPath = "/.well-known/oauth-protected-resource"

const (
	introspectionTimeout  = 5 * time.Second
	introspectionCacheTTL = time.Minute
	maxOAuthResponseBytes = 1 << 20
	// maxAccessTokenLength bounds what an unauthenticated caller can make us
	// forward. Authelia's opaque tokens are about 100 bytes.
	maxAccessTokenLength = 4096
	// refreshTokenPrefix marks Authelia's refresh tokens. Introspection reports
	// them as active without saying what they are, so they are refused up front.
	refreshTokenPrefix = "authelia_rt_"
)

// oauthScopes are the scopes clients are told to request. Without this list,
// clients may ask for every scope the authorization server supports, which it
// refuses for scopes the client is not registered for.
var oauthScopes = []string{"openid", "profile", "email", "offline_access"}

// requiredScope must have been granted to an access token for it to be accepted.
const requiredScope = "openid"

// resourceMetadataURL is the public URL of ResourceMetadataPath, on the same host
// as the MCP endpoint. It is empty if MCPPublicURL is not an absolute URL.
func resourceMetadataURL(cfg config.Config) string {
	if cfg.MCPPublicURL == "" {
		return cfg.PublicURL + ResourceMetadataPath
	}
	u, err := url.Parse(cfg.MCPPublicURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + ResourceMetadataPath
}

// NewResourceMetadataHandler tells MCP clients which authorization server issues
// tokens for /mcp. It responds 404 when OAuth is not configured.
func NewResourceMetadataHandler(cfg config.Config) http.Handler {
	if !cfg.MCPOAuthEnabled() {
		return http.NotFoundHandler()
	}
	metadata := struct {
		Resource               string   `json:"resource"`
		AuthorizationServers   []string `json:"authorization_servers"`
		ScopesSupported        []string `json:"scopes_supported"`
		BearerMethodsSupported []string `json:"bearer_methods_supported"`
	}{cfg.MCPResourceURL(), []string{cfg.MCPOAuthIssuer}, oauthScopes, []string{"header"}}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// Public data, and browser-based MCP clients read it cross-origin.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(metadata)
	})
}

// introspector validates access tokens by asking the authorization server
// (RFC 7662). Accepted tokens are cached briefly, so a revoked token can keep
// working for up to introspectionCacheTTL.
type introspector struct {
	issuer, clientID, clientSecret, resource string
	allowedSubjects                          []string // nil allows any subject

	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	endpoint string                          // from the discovery document, once fetched
	accepted map[[sha256.Size]byte]time.Time // token hash to cache expiry
}

func newIntrospector(cfg config.Config) *introspector {
	return &introspector{
		issuer:          cfg.MCPOAuthIssuer,
		clientID:        cfg.MCPOAuthClientID,
		clientSecret:    cfg.MCPOAuthClientSecret,
		resource:        cfg.MCPResourceURL(),
		allowedSubjects: cfg.MCPAllowedSubjects,
		client: &http.Client{
			Timeout: introspectionTimeout,
			// These requests carry the client secret and a user's token.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("unexpected redirect")
			},
		},
		now:      time.Now,
		accepted: map[[sha256.Size]byte]time.Time{},
	}
}

// valid reports whether token is an active access token for this resource. It
// fails closed: if the authorization server cannot be asked, the token is
// refused.
func (i *introspector) valid(ctx context.Context, token string) bool {
	if len(token) > maxAccessTokenLength || strings.HasPrefix(token, refreshTokenPrefix) {
		return false
	}
	key := sha256.Sum256([]byte(token))
	now := i.now()

	i.mu.Lock()
	expiry, cached := i.accepted[key]
	i.mu.Unlock()
	if cached && now.Before(expiry) {
		return true
	}

	result, err := i.introspect(ctx, token)
	if err != nil {
		slog.Error("MCP OAuth token introspection failed", "err", err)
		return false
	}
	if reason := i.rejection(result, now); reason != "" {
		slog.Warn("MCP OAuth token refused", "reason", reason)
		return false
	}
	if i.allowedSubjects != nil && !slices.Contains(i.allowedSubjects, result.Subject) {
		slog.Warn("MCP OAuth token refused", "reason", "subject not allowed", "sub", result.Subject)
		return false
	}

	expiry = now.Add(introspectionCacheTTL)
	if tokenExpiry := time.Unix(result.Expiry, 0); result.Expiry != 0 && tokenExpiry.Before(expiry) {
		expiry = tokenExpiry
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	for k, e := range i.accepted {
		if !now.Before(e) {
			delete(i.accepted, k)
		}
	}
	i.accepted[key] = expiry
	return true
}

type introspection struct {
	Active   bool     `json:"active"`
	Audience audience `json:"aud"`
	ClientID string   `json:"client_id"`
	Subject  string   `json:"sub"`
	Scope    string   `json:"scope"`
	Expiry   int64    `json:"exp"`
}

// audience is a JSON string or array of strings.
type audience []string

func (a *audience) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*a = audience{one}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(a))
}

// rejection returns why the token must be refused, or "" if it is acceptable.
func (i *introspector) rejection(t introspection, now time.Time) string {
	switch {
	case !t.Active:
		return "inactive"
	case t.Expiry != 0 && !now.Before(time.Unix(t.Expiry, 0)):
		return "expired"
	case t.ClientID != i.clientID:
		return "issued to another client"
	case !slices.Contains(t.Audience, i.resource):
		return "wrong audience"
	case !slices.Contains(strings.Fields(t.Scope), requiredScope):
		return "missing scope"
	}
	return ""
}

func (i *introspector) introspect(ctx context.Context, token string) (introspection, error) {
	var result introspection
	endpoint, err := i.introspectionEndpoint(ctx)
	if err != nil {
		return result, err
	}
	form := url.Values{"token": {token}, "token_type_hint": {"access_token"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// RFC 6749 section 2.3.1: both parts are form-encoded before Basic encoding.
	req.SetBasicAuth(url.QueryEscape(i.clientID), url.QueryEscape(i.clientSecret))
	err = i.doJSON(req, &result)
	return result, err
}

// introspectionEndpoint reads the endpoint from the issuer's discovery document
// on first use, not at startup, so Béilí can start while the issuer is down.
func (i *introspector) introspectionEndpoint(ctx context.Context) (string, error) {
	i.mu.Lock()
	endpoint := i.endpoint
	i.mu.Unlock()
	if endpoint != "" {
		return endpoint, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, i.issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return "", err
	}
	var discovery struct {
		Issuer                string `json:"issuer"`
		IntrospectionEndpoint string `json:"introspection_endpoint"`
	}
	if err := i.doJSON(req, &discovery); err != nil {
		return "", err
	}
	if strings.TrimRight(discovery.Issuer, "/") != i.issuer {
		return "", fmt.Errorf("discovery document is for issuer %q, want %q", discovery.Issuer, i.issuer)
	}
	if discovery.IntrospectionEndpoint == "" {
		return "", errors.New("discovery document has no introspection_endpoint")
	}

	i.mu.Lock()
	i.endpoint = discovery.IntrospectionEndpoint
	i.mu.Unlock()
	return discovery.IntrospectionEndpoint, nil
}

// doJSON decodes a 200 response into v. Its errors never include request or
// response bodies, which can hold tokens.
func (i *introspector) doJSON(req *http.Request, v any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := i.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: status %d", req.Method, req.URL.Path, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxOAuthResponseBytes)).Decode(v); err != nil {
		return fmt.Errorf("%s %s: response is not the expected JSON", req.Method, req.URL.Path)
	}
	return nil
}
