// Package mcpserver exposes Béilí to MCP clients such as Claude.
package mcpserver

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/version"
)

// NewHandler returns the MCP endpoint, protected by cfg.MCPToken. It responds
// 404 to everything when no token is configured.
func NewHandler(cfg config.Config, mealStore *store.MealStore, proposalStore *store.ProposalStore) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "beili", Version: version.Version}, nil)
	addReadTools(server, mealStore)
	addWriteTools(server, cfg.PublicURL, mealStore, proposalStore)

	// Stateless JSON responses survive restarts and proxies that buffer
	// event streams.
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
	return RequireBearerToken(cfg.MCPToken, handler)
}
