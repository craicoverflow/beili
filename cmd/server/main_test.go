package main

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/store"
)

const testToken = "0123456789abcdef0123456789abcdef"

func newTestHandler(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return newHandler(cfg, store.NewMealStore(database), store.NewPlanStore(database),
		store.NewShoppingExtrasStore(database), store.NewProposalStore(database), nil, nil, nil)
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func get(path string, headers ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	return r
}

func mcpRequest(target string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, target,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+testToken)
	return r
}

func TestMCP_DisabledWithoutToken(t *testing.T) {
	h := newTestHandler(t, config.Config{})
	if w := serve(h, mcpRequest("/mcp")); w.Code != http.StatusNotFound {
		t.Errorf("got %d, want 404", w.Code)
	}
}

func TestMCP_BypassesAppMiddleware(t *testing.T) {
	for _, isHA := range []bool{false, true} {
		h := newTestHandler(t, config.Config{MCPToken: testToken, IsHA: isHA})

		r := mcpRequest("/mcp")
		// Each of these would be acted on by the app chain: CSRF, then Compress.
		r.Header.Set("Origin", "https://claude.ai")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Accept-Encoding", "gzip")
		w := serve(h, r)
		if w.Code != http.StatusOK {
			t.Errorf("IsHA=%v: got %d, want 200; body %s", isHA, w.Code, w.Body)
		}
		if enc := w.Header().Get("Content-Encoding"); enc != "" {
			t.Errorf("IsHA=%v: Content-Encoding %q, want none", isHA, enc)
		}
	}
}

func TestApp_StillRejectsCrossSitePosts(t *testing.T) {
	h := newTestHandler(t, config.Config{MCPToken: testToken})
	r := httptest.NewRequest(http.MethodPost, "/meals", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if w := serve(h, r); w.Code != http.StatusForbidden {
		t.Errorf("got %d, want 403", w.Code)
	}
}

func TestApp_MethodOverride(t *testing.T) {
	h := newTestHandler(t, config.Config{})
	r := httptest.NewRequest(http.MethodPost, "/plan/missing", strings.NewReader("_method=DELETE"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if w := serve(h, r); w.Code == http.StatusMethodNotAllowed || w.Code == http.StatusNotFound {
		t.Errorf("got %d: POST was not routed to the DELETE handler", w.Code)
	}
}

func TestIngressPath_IgnoredOutsideHA(t *testing.T) {
	h := newTestHandler(t, config.Config{MCPToken: testToken})
	assertUnprefixed := func(after string) {
		t.Helper()
		if w := serve(h, mcpRequest("/mcp")); w.Code != http.StatusOK {
			t.Errorf("after %s: /mcp got %d, want 200", after, w.Code)
		}
		w := serve(h, get("/meals"))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/meals`) {
			t.Errorf("after %s: /meals got %d, or its links gained a prefix", after, w.Code)
		}
		if loc := serve(h, get("/")).Header().Get("Location"); loc != "/plan" {
			t.Errorf("after %s: / redirects to %q, want /plan", after, loc)
		}
	}
	assertUnprefixed("no ingress header")

	r := mcpRequest("/mcp")
	r.Header.Set("X-Ingress-Path", "/mcp")
	if w := serve(h, r); w.Code != http.StatusOK {
		t.Errorf("/mcp with X-Ingress-Path: got %d, want 200", w.Code)
	}
	assertUnprefixed("X-Ingress-Path on /mcp")

	if w := serve(h, get("/meals", "X-Ingress-Path", "/evil")); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "/evil") {
		t.Errorf("/meals with X-Ingress-Path: got %d, or the header reached the page", w.Code)
	}
	// Were the prefix honoured, this would be stripped to /meals and return 200.
	if w := serve(h, get("/evil/meals", "X-Ingress-Path", "/evil")); w.Code != http.StatusNotFound {
		t.Errorf("/evil/meals: got %d, want 404", w.Code)
	}
	assertUnprefixed("X-Ingress-Path on /meals")
}

func TestIngressPath_HonouredInHA(t *testing.T) {
	h := newTestHandler(t, config.Config{MCPToken: testToken, IsHA: true})
	user := []string{"X-Remote-User-Id", "u1"}

	// A request to /mcp must not be able to set the app's prefix.
	r := mcpRequest("/mcp")
	r.Header.Set("X-Ingress-Path", "/evil")
	serve(h, r)

	if w := serve(h, get("/ingress/meals", append(user, "X-Ingress-Path", "/ingress")...)); w.Code != http.StatusOK {
		t.Errorf("/ingress/meals: got %d, want 200", w.Code)
	}
	if loc := serve(h, get("/", user...)).Header().Get("Location"); loc != "/ingress/plan" {
		t.Errorf("/ redirects to %q, want /ingress/plan", loc)
	}
	if w := serve(h, get("/meals")); w.Code != http.StatusUnauthorized {
		t.Errorf("/meals without a user: got %d, want 401", w.Code)
	}
}

func TestMCP_OAuthDiscovery(t *testing.T) {
	cfg := config.Config{
		MCPToken:             testToken,
		PublicURL:            "https://beili.example.com",
		MCPOAuthIssuer:       "https://auth.example.com",
		MCPOAuthClientID:     "beili-mcp",
		MCPOAuthClientSecret: "secret",
		IsHA:                 true, // app routes need a user in HA mode; this one must not
	}
	const path = "/.well-known/oauth-protected-resource"
	h := newTestHandler(t, cfg)

	w := serve(h, get(path))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q, want 200 application/json", w.Code, w.Header().Get("Content-Type"))
	}
	var got struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	if got.Resource != "https://beili.example.com/mcp" ||
		!slices.Equal(got.AuthorizationServers, []string{"https://auth.example.com"}) {
		t.Errorf("unexpected metadata: %s", w.Body)
	}

	if w := serve(h, httptest.NewRequest(http.MethodPost, path, nil)); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: got %d, want 405", w.Code)
	}

	want := `Bearer resource_metadata="https://beili.example.com` + path + `"`
	if got := serve(h, get("/mcp")).Header().Get("WWW-Authenticate"); got != want {
		t.Errorf("WWW-Authenticate: got %q, want %q", got, want)
	}

	// Partly configured OAuth must not be advertised.
	cfg.MCPOAuthClientSecret = ""
	h = newTestHandler(t, cfg)
	if w := serve(h, get(path)); w.Code != http.StatusNotFound {
		t.Errorf("without a client secret: got %d, want 404", w.Code)
	}
	if got := serve(h, get("/mcp")).Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Errorf("without a client secret: WWW-Authenticate %q, want Bearer", got)
	}
}

func TestMCP_TokenNeverLogged(t *testing.T) {
	var logs bytes.Buffer
	prev, prevFlags, prevChi := slog.Default(), log.Flags(), middleware.DefaultLogger
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	// chi's request logger writes straight to stdout, so slog capture alone would miss it.
	middleware.DefaultLogger = middleware.RequestLogger(&middleware.DefaultLogFormatter{Logger: log.New(&logs, "", 0)})
	t.Cleanup(func() {
		middleware.DefaultLogger = prevChi
		slog.SetDefault(prev)
		// SetDefault also redirected the log package and does not undo that.
		log.SetOutput(os.Stderr)
		log.SetFlags(prevFlags)
	})

	h := newTestHandler(t, config.Config{MCPToken: testToken})
	serve(h, get("/meals"))
	if !strings.Contains(logs.String(), "/meals") {
		t.Fatalf("chi request log was not captured: %s", &logs)
	}
	logs.Reset()

	if w := serve(h, get("/mcp?token="+testToken)); w.Code != http.StatusUnauthorized {
		t.Errorf("query token: got %d, want 401", w.Code)
	}
	if w := serve(h, mcpRequest("/mcp?token="+testToken)); w.Code != http.StatusOK {
		t.Errorf("header token: got %d, want 200", w.Code)
	}

	got := logs.String()
	for _, want := range []string{"method=GET", "method=POST", "path=/mcp", "status=401", "status=200", "duration="} {
		if !strings.Contains(got, want) {
			t.Errorf("request log lacks %q: %s", want, got)
		}
	}
	if strings.Contains(got, testToken[:8]) {
		t.Errorf("token leaked into logs: %s", got)
	}
}

// The handler tests build their own router, so only this shows the app has the
// route.
func TestShoppingApprovalIsRouted(t *testing.T) {
	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	h := newHandler(config.Config{}, store.NewMealStore(database), store.NewPlanStore(database),
		store.NewShoppingExtrasStore(database), store.NewProposalStore(database), nil, nil, nil)

	w := serve(h, httptest.NewRequest(http.MethodPost, "/proposals/gone/shopping", nil))

	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/proposals" {
		t.Errorf("status %d, location %q; want 303 to /proposals", w.Code, w.Header().Get("Location"))
	}
}
