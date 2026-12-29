package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/mcpserver"
)

const testToken = "0123456789abcdef0123456789abcdef"

func toolsListRequest(target string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, target,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	return r
}

func TestNewHandler_NoTokenIsNotFound(t *testing.T) {
	h := mcpserver.NewHandler(config.Config{}, nil, nil, nil, nil)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		// An empty bearer token must not match the empty configured one.
		for _, authorization := range []string{"", "Bearer ", "Bearer " + testToken} {
			r := httptest.NewRequest(method, "/mcp", nil)
			r.Header.Set("Authorization", authorization)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s with Authorization %q: got %d, want 404", method, authorization, w.Code)
			}
		}
	}
}

func TestNewHandler_ValidTokenReachesMCP(t *testing.T) {
	r := toolsListRequest("/mcp")
	r.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	mcpserver.NewHandler(config.Config{MCPToken: testToken}, nil, nil, nil, nil).ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200; body %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type: got %q, want application/json", ct)
	}
	if id := w.Header().Get("Mcp-Session-Id"); id != "" {
		t.Errorf("Mcp-Session-Id: got %q, want none from a stateless server", id)
	}
	var resp struct {
		JSONRPC string           `json:"jsonrpc"`
		ID      int              `json:"id"`
		Result  *json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	if resp.JSONRPC != "2.0" || resp.ID != 1 || resp.Result == nil {
		t.Errorf("unexpected JSON-RPC response: %s", w.Body)
	}
}

func TestRequireBearerToken(t *testing.T) {
	tests := []struct {
		name          string
		target        string
		authorization string
		wantPass      bool
	}{
		{"valid", "/mcp", "Bearer " + testToken, true},
		{"scheme is case-insensitive", "/mcp", "bearer " + testToken, true},
		{"missing", "/mcp", "", false},
		{"wrong", "/mcp", "Bearer " + strings.Repeat("x", len(testToken)), false},
		{"empty", "/mcp", "Bearer ", false},
		{"prefix of token", "/mcp", "Bearer " + testToken[:31], false},
		{"token plus suffix", "/mcp", "Bearer " + testToken + "x", false},
		{"no scheme", "/mcp", testToken, false},
		{"other scheme", "/mcp", "Basic " + testToken, false},
		{"query token", "/mcp?token=" + testToken, "", false},
		{"query access_token", "/mcp?access_token=" + testToken, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := false
			h := mcpserver.RequireBearerToken(testToken, "", nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				ran = true
			}))
			r := toolsListRequest(tt.target)
			if tt.authorization != "" {
				r.Header.Set("Authorization", tt.authorization)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			if ran != tt.wantPass {
				t.Errorf("handler ran = %v, want %v", ran, tt.wantPass)
			}
			if tt.wantPass {
				return
			}
			if w.Code != http.StatusUnauthorized {
				t.Errorf("status: got %d, want 401", w.Code)
			}
			if got := w.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Errorf("WWW-Authenticate: got %q, want Bearer", got)
			}
		})
	}
}

func TestConfigLoad_MCPToken(t *testing.T) {
	tests := []struct {
		name, token string
		wantEnabled bool
		wantError   bool
	}{
		{"unset", "", false, false},
		{"valid", testToken, true, false},
		{"too short", testToken[:31], false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureSlog(t)
			t.Setenv("MCP_TOKEN", tt.token)
			t.Setenv("PUBLIC_URL", "https://beili.example.com/")

			cfg := config.Load()

			if got := cfg.MCPToken != ""; got != tt.wantEnabled {
				t.Errorf("MCP enabled = %v, want %v", got, tt.wantEnabled)
			}
			if cfg.PublicURL != "https://beili.example.com" {
				t.Errorf("PublicURL: got %q, want no trailing slash", cfg.PublicURL)
			}
			if got := strings.Contains(logs.String(), "level=ERROR"); got != tt.wantError {
				t.Errorf("error logged = %v, want %v: %s", got, tt.wantError, logs)
			}
			// A prefix check also catches a truncated token being logged.
			if tt.token != "" && strings.Contains(logs.String(), tt.token[:8]) {
				t.Errorf("token leaked into logs: %s", logs)
			}

			w := httptest.NewRecorder()
			mcpserver.NewHandler(cfg, nil, nil, nil, nil).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/mcp", nil))
			want := http.StatusNotFound
			if tt.wantEnabled {
				want = http.StatusUnauthorized
			}
			if w.Code != want {
				t.Errorf("unauthenticated request: got %d, want %d", w.Code, want)
			}
		})
	}
}

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev, prevFlags := slog.Default(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(prev)
		// SetDefault also redirected the log package and does not undo that.
		log.SetOutput(os.Stderr)
		log.SetFlags(prevFlags)
	})
	return &buf
}

func TestToolsList(t *testing.T) {
	var got struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Annotations struct {
				ReadOnlyHint bool `json:"readOnlyHint"`
			} `json:"annotations"`
			InputSchema struct {
				Required []string `json:"required"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	newTestServerWith(t, config.Config{MCPToken: testToken, ShoppingList: true}).rpc("tools/list", map[string]any{}, &got)

	type tool struct {
		required []string
		readOnly bool
	}
	tools := map[string]tool{}
	for _, tl := range got.Tools {
		tools[tl.Name] = tool{tl.InputSchema.Required, tl.Annotations.ReadOnlyHint}
		if tl.Description == "" {
			t.Errorf("%s: no description", tl.Name)
		}
	}
	// Exactly these: nothing may let a client approve or delete.
	want := map[string]tool{
		"list_recipes":           {nil, true},
		"get_recipe":             {[]string{"id"}, true},
		"get_meal_plan":          {nil, true},
		"get_meal_history":       {nil, true},
		"preview_shopping_list":  {nil, true},
		"propose_edit":           {[]string{"id", "summary"}, false},
		"propose_import":         {[]string{"name", "servings", "ingredients", "instructions"}, false},
		"propose_shopping_items": {nil, false},
	}
	if !reflect.DeepEqual(tools, want) {
		t.Errorf("tools: got %v, want %v", tools, want)
	}
}
