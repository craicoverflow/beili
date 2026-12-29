package mcpserver

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/config"
)

const (
	staticToken = "0123456789abcdef0123456789abcdef"
	oauthToken  = "authelia_at_secret-access-token"
	publicURL   = "https://beili.example.com"
	// Characters that must survive the form encoding inside Basic auth.
	oauthSecret = "s3cret+/%:"
)

// fakeIssuer is an authorization server that answers every introspection with
// response, after checking the client credentials.
type fakeIssuer struct {
	*httptest.Server
	status         int
	response       map[string]any
	introspections atomic.Int32
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{status: http.StatusOK, response: activeToken()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 f.URL,
			"introspection_endpoint": f.URL + "/introspect",
		})
	})
	mux.HandleFunc("POST /introspect", func(w http.ResponseWriter, r *http.Request) {
		f.introspections.Add(1)
		id, secret, _ := r.BasicAuth()
		if id != "beili-mcp" || secret != "s3cret%2B%2F%25%3A" {
			t.Errorf("client credentials: got %q, %q", id, secret)
		}
		if got := r.PostFormValue("token"); got != oauthToken {
			t.Errorf("introspected token: got %q", got)
		}
		w.WriteHeader(f.status)
		_ = json.NewEncoder(w).Encode(f.response)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func activeToken() map[string]any {
	return map[string]any{
		"active":    true,
		"client_id": "beili-mcp",
		"aud":       []string{publicURL + "/mcp"},
		"scope":     "openid profile offline_access",
		"exp":       time.Now().Add(time.Hour).Unix(),
	}
}

func oauthConfig(issuer string) config.Config {
	return config.Config{
		MCPToken:             staticToken,
		PublicURL:            publicURL,
		MCPOAuthIssuer:       issuer,
		MCPOAuthClientID:     "beili-mcp",
		MCPOAuthClientSecret: oauthSecret,
	}
}

func callMCP(h http.Handler, target, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, target,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestOAuth_TokenAccepted(t *testing.T) {
	issuer := newFakeIssuer(t)
	h := NewHandler(oauthConfig(issuer.URL), nil, nil, nil, nil)
	for range 2 {
		if w := callMCP(h, "/mcp", oauthToken); w.Code != http.StatusOK {
			t.Fatalf("got %d, want 200; body %s", w.Code, w.Body)
		}
	}
	if n := issuer.introspections.Load(); n != 1 {
		t.Errorf("introspected %d times, want 1 and then the cache", n)
	}
}

func TestOAuth_TokenRejected(t *testing.T) {
	set := func(key string, value any) func(*fakeIssuer) {
		return func(f *fakeIssuer) { f.response[key] = value }
	}
	tests := map[string]func(*fakeIssuer){
		"inactive":         func(f *fakeIssuer) { f.response = map[string]any{"active": false} },
		"expired":          set("exp", time.Now().Add(-time.Minute).Unix()),
		"other client":     set("client_id", "immich"),
		"other audience":   set("aud", "https://other.example.com"),
		"no audience":      func(f *fakeIssuer) { delete(f.response, "aud") },
		"parent audience":  set("aud", []string{publicURL}),
		"no openid scope":  set("scope", "profile"),
		"similar scope":    set("scope", "openidx"),
		"issuer error":     func(f *fakeIssuer) { f.status = http.StatusInternalServerError },
		"malformed fields": set("active", "yes"),
		"issuer down":      func(f *fakeIssuer) { f.Close() },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			issuer := newFakeIssuer(t)
			change(issuer)
			h := NewHandler(oauthConfig(issuer.URL), nil, nil, nil, nil)
			w := callMCP(h, "/mcp", oauthToken)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("got %d, want 401", w.Code)
			}
			want := `Bearer resource_metadata="` + publicURL + `/.well-known/oauth-protected-resource"`
			if got := w.Header().Get("WWW-Authenticate"); got != want {
				t.Errorf("WWW-Authenticate: got %q, want %q", got, want)
			}
			// Trouble with the issuer must not lock out the static token.
			if w := callMCP(h, "/mcp", staticToken); w.Code != http.StatusOK {
				t.Errorf("MCP_TOKEN: got %d, want 200", w.Code)
			}
		})
	}
}

func TestOAuth_RejectedWithoutAskingIssuer(t *testing.T) {
	issuer := newFakeIssuer(t)
	h := NewHandler(oauthConfig(issuer.URL), nil, nil, nil, nil)
	for name, req := range map[string][2]string{
		"no token":      {"/mcp", ""},
		"query token":   {"/mcp?access_token=" + oauthToken, ""},
		"refresh token": {"/mcp", "authelia_rt_secret"},
		"huge token":    {"/mcp", strings.Repeat("x", maxAccessTokenLength+1)},
	} {
		if w := callMCP(h, req[0], req[1]); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: got %d, want 401", name, w.Code)
		}
	}
	if n := issuer.introspections.Load(); n != 0 {
		t.Errorf("introspected %d times, want 0", n)
	}
}

func TestOAuth_CacheExpires(t *testing.T) {
	for name, tt := range map[string]struct {
		tokenLife, elapsed time.Duration
		wantCached         bool
	}{
		"within TTL":        {time.Hour, introspectionCacheTTL - time.Second, true},
		"after TTL":         {time.Hour, introspectionCacheTTL, false},
		"token expired too": {10 * time.Second, 11 * time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := newFakeIssuer(t)
			now := time.Now()
			i := newIntrospector(oauthConfig(issuer.URL))
			i.now = func() time.Time { return now }
			issuer.response["exp"] = now.Add(tt.tokenLife).Unix()
			if !i.valid(t.Context(), oauthToken) {
				t.Fatal("active token refused")
			}
			// Revoked at the issuer: only the cache can still accept it.
			issuer.response = map[string]any{"active": false}
			now = now.Add(tt.elapsed)
			if got := i.valid(t.Context(), oauthToken); got != tt.wantCached {
				t.Errorf("valid after %v = %v, want %v", tt.elapsed, got, tt.wantCached)
			}
		})
	}
}

func TestOAuth_DiscoveryIssuerMustMatch(t *testing.T) {
	issuer := newFakeIssuer(t)
	other := httptest.NewServer(issuer.Config.Handler) // serves issuer's document
	t.Cleanup(other.Close)
	if w := callMCP(NewHandler(oauthConfig(other.URL), nil, nil, nil, nil), "/mcp", oauthToken); w.Code != http.StatusUnauthorized {
		t.Errorf("got %d, want 401", w.Code)
	}
}

func TestOAuth_AllowedSubjects(t *testing.T) {
	for name, tt := range map[string]struct {
		env  string
		sub  any // nil leaves sub out of the introspection response
		want int
	}{
		"listed":             {"sub-one, sub-two", "sub-two", http.StatusOK},
		"unlisted":           {"sub-one,sub-two", "sub-three", http.StatusUnauthorized},
		"partial match":      {"sub-one", "sub-on", http.StatusUnauthorized},
		"no sub":             {"sub-one,", nil, http.StatusUnauthorized},
		"only separators":    {" , ", "sub-one", http.StatusUnauthorized},
		"empty list":         {"", "sub-three", http.StatusOK},
		"empty list, no sub": {"", nil, http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := newFakeIssuer(t)
			if tt.sub != nil {
				issuer.response["sub"] = tt.sub
			}
			t.Setenv("MCP_ALLOWED_SUBJECTS", tt.env)
			cfg := oauthConfig(issuer.URL)
			cfg.MCPAllowedSubjects = config.Load().MCPAllowedSubjects

			var logs bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })

			h := NewHandler(cfg, nil, nil, nil, nil)
			for range 2 { // a refusal must not be cached as accepted
				if w := callMCP(h, "/mcp", oauthToken); w.Code != tt.want {
					t.Errorf("got %d, want %d", w.Code, tt.want)
				}
			}
			if sub, ok := tt.sub.(string); ok && tt.want != http.StatusOK && !strings.Contains(logs.String(), "sub="+sub) {
				t.Errorf("refused sub not logged: %s", &logs)
			}
			if strings.Contains(logs.String(), oauthToken) {
				t.Errorf("token leaked into logs: %s", &logs)
			}
			if w := callMCP(h, "/mcp", staticToken); w.Code != http.StatusOK {
				t.Errorf("MCP_TOKEN: got %d, want 200", w.Code)
			}
		})
	}
}

func TestOAuth_MCPPublicURL(t *testing.T) {
	const mcpURL = "https://beili-mcp.example.com/mcp"
	for name, tt := range map[string]struct {
		env, wantResource, wantMetadata, otherAudience string
	}{
		"unset":          {"", publicURL + "/mcp", publicURL + ResourceMetadataPath, mcpURL},
		"set":            {mcpURL, mcpURL, "https://beili-mcp.example.com" + ResourceMetadataPath, publicURL + "/mcp"},
		"trailing slash": {mcpURL + "/", mcpURL, "https://beili-mcp.example.com" + ResourceMetadataPath, publicURL + "/mcp"},
	} {
		t.Run(name, func(t *testing.T) {
			issuer := newFakeIssuer(t)
			t.Setenv("MCP_TOKEN", staticToken)
			t.Setenv("PUBLIC_URL", publicURL)
			t.Setenv("MCP_OAUTH_ISSUER", issuer.URL)
			t.Setenv("MCP_OAUTH_CLIENT_ID", "beili-mcp")
			t.Setenv("MCP_OAUTH_CLIENT_SECRET", oauthSecret)
			t.Setenv("MCP_PUBLIC_URL", tt.env)
			t.Setenv("MCP_ALLOWED_SUBJECTS", "")
			cfg := config.Load()

			if cfg.PublicURL != publicURL {
				t.Errorf("PublicURL: got %q, want %q", cfg.PublicURL, publicURL)
			}
			w := httptest.NewRecorder()
			NewResourceMetadataHandler(cfg).ServeHTTP(w, httptest.NewRequest(http.MethodGet, ResourceMetadataPath, nil))
			var got struct {
				Resource string `json:"resource"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode %q: %v", w.Body, err)
			}
			if got.Resource != tt.wantResource {
				t.Errorf("resource: got %q, want %q", got.Resource, tt.wantResource)
			}

			h := NewHandler(cfg, nil, nil, nil, nil)
			want := `Bearer resource_metadata="` + tt.wantMetadata + `"`
			if got := callMCP(h, "/mcp", "").Header().Get("WWW-Authenticate"); got != want {
				t.Errorf("WWW-Authenticate: got %q, want %q", got, want)
			}
			issuer.response["aud"] = tt.otherAudience
			if w := callMCP(h, "/mcp", oauthToken); w.Code != http.StatusUnauthorized {
				t.Errorf("audience %q: got %d, want 401", tt.otherAudience, w.Code)
			}
			issuer.response["aud"] = tt.wantResource
			if w := callMCP(h, "/mcp", oauthToken); w.Code != http.StatusOK {
				t.Errorf("audience %q: got %d, want 200", tt.wantResource, w.Code)
			}
		})
	}
}
