package config

import (
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// minMCPTokenLength rejects guessable tokens: /mcp is reachable from the
// internet with the token as its only protection.
const minMCPTokenLength = 32

// Config holds all runtime configuration for the server.
type Config struct {
	Port               int
	DataDir            string
	BasePath           string // URL prefix when running behind HA ingress proxy
	IsHA               bool
	ShoppingList       bool   // enable the weekly shopping list feature
	ShoppingWebhookURL string // webhook URL for adding ingredients to HA shopping list (legacy fallback)
	// OurGroceries: when all three are set, shopping items are pushed straight
	// into a shared OurGroceries list (with per-item note metadata) instead of
	// the legacy HA webhook.
	OurGroceriesEmail    string
	OurGroceriesPassword string
	OurGroceriesListID   string
	AIProvider           string // ai provider name ("gemini" or "anthropic"); empty disables import standardisation
	GeminiAPIKey         string
	GeminiModel          string // gemini model ID, e.g. "gemini-2.5-flash"
	AnthropicAPIKey      string
	AnthropicModel       string // claude model ID, e.g. "claude-haiku-5-5"
	// AnthropicReviseModel is the (stronger) model that rewrites a recipe from
	// cooking feedback. Revision needs ANTHROPIC_API_KEY regardless of
	// AI_PROVIDER.
	AnthropicReviseModel string
	BaseServings         int    // serving size all recipes are normalised to on save
	MCPToken             string // bearer token for /mcp; empty disables the endpoint. Never log it.
	PublicURL            string // external base URL without a trailing slash, for links sent to MCP clients
	// MCP OAuth: when all three are set (plus PublicURL and MCPToken), /mcp also
	// accepts access tokens issued by this authorization server.
	MCPOAuthIssuer       string // issuer URL without a trailing slash
	MCPOAuthClientID     string
	MCPOAuthClientSecret string // never log it
	// MCPPublicURL is the full public URL of the MCP endpoint, for when it is
	// served from another host than PublicURL. Empty means PublicURL + "/mcp".
	MCPPublicURL string
	// MCPAllowedSubjects limits OAuth sign-in to these OIDC subjects. Nil means
	// no limit; non-nil but empty refuses every OAuth token.
	MCPAllowedSubjects []string
}

// Load reads configuration from environment variables, applying defaults based
// on whether the process is running inside a Home Assistant addon container
// (detected via the SUPERVISOR_TOKEN env var).
func Load() Config {
	isHA := os.Getenv("SUPERVISOR_TOKEN") != ""

	port := 8080
	dataDir := "./data"
	if isHA {
		port = 8099
		dataDir = "/data"
	}

	if v := os.Getenv("PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}
	if v := os.Getenv("DATA_DIR"); v != "" {
		dataDir = v
	}

	basePath := os.Getenv("INGRESS_PATH") // injected by HA supervisor
	// Shopping list renders by default; set FEATURE_SHOPPING_LIST=false to hide it.
	shoppingList := os.Getenv("FEATURE_SHOPPING_LIST") != "false"

	// Shopping webhook: prefer SHOPPING_WEBHOOK_URL (full URL); otherwise combine
	// SHOPPING_WEBHOOK_BASE + SHOPPING_WEBHOOK_SLUG.
	// In HA addon mode the default base is http://homeassistant:8123 (the HA Core
	// hostname inside the addon network); locally it falls back to localhost:8123.
	shoppingWebhookURL := os.Getenv("SHOPPING_WEBHOOK_URL")
	if shoppingWebhookURL == "" {
		if slug := os.Getenv("SHOPPING_WEBHOOK_SLUG"); slug != "" {
			base := os.Getenv("SHOPPING_WEBHOOK_BASE")
			if base == "" {
				if isHA {
					base = "http://homeassistant:8123"
				} else {
					base = "http://localhost:8123"
				}
			}
			shoppingWebhookURL = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(slug, "/")
		}
	}

	ourGroceriesEmail := os.Getenv("OURGROCERIES_EMAIL")
	ourGroceriesPassword := os.Getenv("OURGROCERIES_PASSWORD")
	ourGroceriesListID := os.Getenv("OURGROCERIES_LIST_ID")

	aiProvider := os.Getenv("AI_PROVIDER")
	geminiAPIKey := os.Getenv("GEMINI_API_KEY")
	if geminiAPIKey != "" && aiProvider == "" {
		aiProvider = "gemini"
	}
	geminiModel := os.Getenv("GEMINI_MODEL")
	if geminiModel == "" {
		geminiModel = "gemini-2.5-flash"
	}

	anthropicAPIKey := os.Getenv("ANTHROPIC_API_KEY")
	if anthropicAPIKey != "" && aiProvider == "" {
		aiProvider = "anthropic"
	}
	anthropicModel := os.Getenv("ANTHROPIC_MODEL")
	if anthropicModel == "" {
		anthropicModel = "claude-haiku-5-5"
	}

	anthropicReviseModel := os.Getenv("ANTHROPIC_REVISE_MODEL")
	if anthropicReviseModel == "" {
		anthropicReviseModel = "claude-sonnet-5-5"
	}

	baseServings := 5
	if v := os.Getenv("BASE_SERVINGS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			baseServings = n
		}
	}

	mcpToken := os.Getenv("MCP_TOKEN")
	if mcpToken != "" && len(mcpToken) < minMCPTokenLength {
		slog.Error("MCP_TOKEN is too short, /mcp stays disabled", "min_length", minMCPTokenLength)
		mcpToken = ""
	}

	cfg := Config{
		Port:                 port,
		DataDir:              dataDir,
		BasePath:             basePath,
		IsHA:                 isHA,
		ShoppingList:         shoppingList,
		ShoppingWebhookURL:   shoppingWebhookURL,
		OurGroceriesEmail:    ourGroceriesEmail,
		OurGroceriesPassword: ourGroceriesPassword,
		OurGroceriesListID:   ourGroceriesListID,
		AIProvider:           aiProvider,
		GeminiAPIKey:         geminiAPIKey,
		GeminiModel:          geminiModel,
		AnthropicAPIKey:      anthropicAPIKey,
		AnthropicModel:       anthropicModel,
		AnthropicReviseModel: anthropicReviseModel,
		BaseServings:         baseServings,
		MCPToken:             mcpToken,
		PublicURL:            strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"),
		MCPOAuthIssuer:       strings.TrimRight(os.Getenv("MCP_OAUTH_ISSUER"), "/"),
		MCPOAuthClientID:     os.Getenv("MCP_OAUTH_CLIENT_ID"),
		MCPOAuthClientSecret: os.Getenv("MCP_OAUTH_CLIENT_SECRET"),
		MCPPublicURL:         strings.TrimRight(os.Getenv("MCP_PUBLIC_URL"), "/"),
		MCPAllowedSubjects:   parseSubjects(os.Getenv("MCP_ALLOWED_SUBJECTS")),
	}

	if cfg.MCPPublicURL != "" {
		if u, err := url.Parse(cfg.MCPPublicURL); err != nil || u.Scheme != "https" || u.Host == "" {
			slog.Error("MCP_PUBLIC_URL is not an https URL, OAuth sign-in to /mcp may not work")
		}
	}
	if cfg.MCPAllowedSubjects != nil && len(cfg.MCPAllowedSubjects) == 0 {
		slog.Error("MCP_ALLOWED_SUBJECTS is set but lists no subjects, every MCP OAuth token will be refused")
	}

	if !cfg.MCPOAuthEnabled() && (cfg.MCPOAuthIssuer != "" || cfg.MCPOAuthClientID != "" || cfg.MCPOAuthClientSecret != "") {
		slog.Error("MCP OAuth is only partly configured and stays disabled",
			"needs", "MCP_TOKEN, PUBLIC_URL, MCP_OAUTH_ISSUER, MCP_OAUTH_CLIENT_ID, MCP_OAUTH_CLIENT_SECRET")
	}

	slog.Info("config loaded",
		"port", cfg.Port,
		"data_dir", cfg.DataDir,
		"base_path", cfg.BasePath,
		"ha_mode", cfg.IsHA,
		"shopping_list", cfg.ShoppingList,
		"shopping_webhook", shoppingWebhookURL != "",
		"ourgroceries", cfg.OurGroceriesConfigured(),
		"ai_provider", cfg.AIProvider,
		"gemini_model", cfg.GeminiModel,
		"base_servings", cfg.BaseServings,
		"mcp_enabled", cfg.MCPToken != "",
		"mcp_oauth", cfg.MCPOAuthEnabled(),
	)

	return cfg
}

// parseSubjects splits a comma-separated list, ignoring blank entries. It
// returns nil only for an unset or empty value, so that a mangled list such as
// "," refuses everyone instead of lifting the limit.
func parseSubjects(v string) []string {
	if v == "" {
		return nil
	}
	subjects := []string{}
	for s := range strings.SplitSeq(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			subjects = append(subjects, s)
		}
	}
	return subjects
}

// MCPOAuthEnabled reports whether /mcp accepts OAuth access tokens. MCPToken is
// required too, because it is the switch for the whole endpoint.
func (c Config) MCPOAuthEnabled() bool {
	return c.MCPToken != "" && c.PublicURL != "" &&
		c.MCPOAuthIssuer != "" && c.MCPOAuthClientID != "" && c.MCPOAuthClientSecret != ""
}

// MCPResourceURL is the OAuth resource identifier of the MCP endpoint. It must
// equal the URL users enter in their MCP client.
func (c Config) MCPResourceURL() string {
	if c.MCPPublicURL != "" {
		return c.MCPPublicURL
	}
	return c.PublicURL + "/mcp"
}

// OurGroceriesConfigured reports whether all OurGroceries credentials and a
// target list are set, enabling the direct push path.
func (c Config) OurGroceriesConfigured() bool {
	return c.OurGroceriesEmail != "" && c.OurGroceriesPassword != "" && c.OurGroceriesListID != ""
}

// ShoppingPushEnabled reports whether any "add to shopping list" target is
// configured (OurGroceries direct push, or the legacy HA webhook). Used to
// decide whether to show the shopping controls in the UI.
func (c Config) ShoppingPushEnabled() bool {
	return c.OurGroceriesConfigured() || c.ShoppingWebhookURL != ""
}
