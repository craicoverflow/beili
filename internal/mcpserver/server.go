// Package mcpserver exposes Béilí to MCP clients such as Claude.
package mcpserver

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/version"
)

// NewHandler returns the MCP endpoint, protected by cfg.MCPToken and, when
// configured, by OAuth access tokens. It responds 404 to everything when no
// MCPToken is configured. og may be nil.
func NewHandler(cfg config.Config, mealStore *store.MealStore, planStore *store.PlanStore, proposalStore *store.ProposalStore, og *ourgroceries.Client) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "beili", Version: version.Version}, nil)
	addReadTools(server, mealStore)
	addPlanTools(server, planStore)
	addHistoryTools(server, mealStore)
	addWriteTools(server, cfg.PublicURL, mealStore, proposalStore)
	if cfg.ShoppingList {
		addShoppingTools(server, cfg, planStore, mealStore, proposalStore, og)
	}

	// Stateless JSON responses survive restarts and proxies that buffer
	// event streams.
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
	if !cfg.MCPOAuthEnabled() {
		return RequireBearerToken(cfg.MCPToken, "", nil, handler)
	}
	return RequireBearerToken(cfg.MCPToken, resourceMetadataURL(cfg), newIntrospector(cfg).valid, handler)
}
