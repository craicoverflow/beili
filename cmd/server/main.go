package main

import (
	"context"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/craicoverflow/beili/internal/ai"
	"github.com/craicoverflow/beili/internal/auth"
	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/handlers"
	"github.com/craicoverflow/beili/internal/mcpserver"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/static"
)

func main() {
	cfg := config.Load()

	var logHandler slog.Handler
	if cfg.IsHA {
		logHandler = slog.NewJSONHandler(os.Stdout, nil)
	} else {
		logHandler = slog.NewTextHandler(os.Stdout, nil)
	}
	slog.SetDefault(slog.New(logHandler))

	database, err := db.Open(cfg.DataDir)
	if err != nil {
		slog.Error("open database", "err", err)
		os.Exit(1)
	}
	defer func() { _ = database.Close() }()

	mealStore := store.NewMealStore(database)
	planStore := store.NewPlanStore(database)
	shoppingExtrasStore := store.NewShoppingExtrasStore(database)
	proposalStore := store.NewProposalStore(database)

	var aiProvider ai.Provider
	switch {
	case cfg.AIProvider == "anthropic" && cfg.AnthropicAPIKey != "":
		aiProvider = ai.NewAnthropicProvider(cfg.AnthropicAPIKey, cfg.AnthropicModel)
		slog.Info("AI recipe import standardisation enabled", "provider", "anthropic", "model", cfg.AnthropicModel)
	case cfg.AIProvider == "gemini" && cfg.GeminiAPIKey != "":
		p, err := ai.NewGeminiProvider(context.Background(), cfg.GeminiAPIKey, cfg.GeminiModel)
		if err != nil {
			slog.Warn("gemini provider init failed, AI normalisation disabled", "err", err)
		} else {
			aiProvider = p
			slog.Info("AI recipe import standardisation enabled", "provider", "gemini", "model", cfg.GeminiModel)
		}
	}

	// Revision needs a Claude key but not AI_PROVIDER=anthropic, so a Gemini
	// import setup can still revise recipes with Sonnet.
	var reviser ai.Reviser
	if cfg.AnthropicAPIKey != "" {
		reviser = ai.NewAnthropicProvider(cfg.AnthropicAPIKey, cfg.AnthropicReviseModel)
		slog.Info("AI recipe revision enabled", "model", cfg.AnthropicReviseModel)
	}

	var ogClient *ourgroceries.Client
	if cfg.OurGroceriesConfigured() {
		ogClient = ourgroceries.New(cfg.OurGroceriesEmail, cfg.OurGroceriesPassword)
		slog.Info("OurGroceries integration enabled", "list_id", cfg.OurGroceriesListID)
	}

	handler := newHandler(cfg, mealStore, planStore, shoppingExtrasStore, proposalStore, aiProvider, reviser, ogClient)

	addr := fmt.Sprintf(":%d", cfg.Port)
	slog.Info("server starting", "addr", addr)

	if err := http.ListenAndServe(addr, handler); err != nil {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
}

// newHandler routes /mcp and its OAuth metadata to the MCP server and everything
// else to the web app.
//
// They are matched before the app router, not registered on it, so the app's
// ingress, CSRF and method-override middleware never see MCP requests. The app
// router is not mounted under another chi router because that would fix the
// route path and method before those middleware rewrite them.
func newHandler(
	cfg config.Config,
	mealStore *store.MealStore,
	planStore *store.PlanStore,
	shoppingExtrasStore *store.ShoppingExtrasStore,
	proposalStore *store.ProposalStore,
	aiProvider ai.Provider,
	reviser ai.Reviser,
	ogClient *ourgroceries.Client,
) http.Handler {
	app := newAppRouter(cfg, mealStore, planStore, shoppingExtrasStore, proposalStore, aiProvider, reviser, ogClient)
	mcpHandler := logWithoutQuery(middleware.Recoverer(mcpserver.NewHandler(cfg, mealStore, planStore, proposalStore, ogClient)))

	metadataHandler := logWithoutQuery(mcpserver.NewResourceMetadataHandler(cfg))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			mcpHandler.ServeHTTP(w, r)
		case mcpserver.ResourceMetadataPath:
			metadataHandler.ServeHTTP(w, r)
		default:
			app.ServeHTTP(w, r)
		}
	})
}

// logWithoutQuery logs requests without their query string. chi's logger prints
// the full URI, which would record a token mistakenly sent as /mcp?token=….
func logWithoutQuery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		defer func() {
			slog.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"duration", time.Since(start),
			)
		}()
		next.ServeHTTP(ww, r)
	})
}

// newAppRouter builds the web app: its middleware chain, pages and JSON API.
func newAppRouter(
	cfg config.Config,
	mealStore *store.MealStore,
	planStore *store.PlanStore,
	shoppingExtrasStore *store.ShoppingExtrasStore,
	proposalStore *store.ProposalStore,
	aiProvider ai.Provider,
	reviser ai.Reviser,
	ogClient *ourgroceries.Client,
) http.Handler {
	mealsHandler := handlers.NewMealsHandler(mealStore, cfg)
	feedbackHandler := handlers.NewFeedbackHandler(mealStore, reviser, cfg)
	scrapeHandler := handlers.NewScrapeHandler(cfg, aiProvider)
	shareHandler := handlers.NewShareHandler(scrapeHandler, mealStore, cfg)
	searchHandler := handlers.NewSearchHandler(mealStore, cfg)
	planHandler := handlers.NewPlanHandler(planStore, mealStore, cfg)

	shoppingHandler := handlers.NewShoppingHandler(planStore, mealStore, shoppingExtrasStore, ogClient, cfg)
	duplicateHandler := handlers.NewDuplicateHandler(mealStore, cfg)
	cookedHandler := handlers.NewCookedHandler(mealStore, cfg)
	randomHandler := handlers.NewRandomHandler(mealStore, cfg)
	exportHandler := handlers.NewExportHandler(mealStore, cfg)
	apiHandler := handlers.NewAPIHandler(planStore, mealStore, cfg)
	shoppingWebhookHandler := handlers.NewShoppingWebhookHandler(cfg, ogClient, mealStore)
	proposalsHandler := handlers.NewProposalsHandler(proposalStore, mealStore, planStore, ogClient, cfg)

	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))

	// HA ingress: pick up base path from proxy header on first request. Only HA's
	// proxy sets this header; elsewhere any client could, and would change the
	// prefix for everyone.
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cfg.IsHA && cfg.BasePath == "" {
				if p := r.Header.Get("X-Ingress-Path"); p != "" {
					cfg.BasePath = p
				}
			}
			// Strip the ingress prefix if HA forwards the full path (some versions don't strip it)
			if cfg.BasePath != "" && strings.HasPrefix(r.URL.Path, cfg.BasePath) {
				r.URL.Path = strings.TrimPrefix(r.URL.Path, cfg.BasePath)
				if r.URL.RawPath != "" {
					r.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, cfg.BasePath)
				}
				if r.URL.Path == "" {
					r.URL.Path = "/"
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	// HA auth: validate X-Remote-User-Id header in HA mode, extract user into context
	r.Use(auth.Middleware(cfg, "/api/plan/"))

	// Reject cross-site mutating requests (Sec-Fetch-Site / Origin check, no token needed)
	r.Use(auth.CSRFMiddleware(cfg))

	// Method override: HTML forms can only POST; check _method field for PUT/DELETE
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				if m := r.FormValue("_method"); m == "PUT" || m == "DELETE" {
					r.Method = m
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	// Vendored static assets (Tailwind build + htmx), embedded at compile time —
	// never fetched from a CDN at runtime.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.FS(static.FS))))
	r.Get("/sw.js", func(w http.ResponseWriter, r *http.Request) {
		data, err := static.FS.ReadFile("sw.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})

	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cfg.BasePath+"/plan", http.StatusFound)
	})

	// Meals
	r.Get("/meals", mealsHandler.HandleList)
	r.Get("/meals/new", mealsHandler.HandleNew)
	r.Post("/meals", mealsHandler.HandleCreate)
	r.Get("/meals/{id}", mealsHandler.HandleDetail)
	r.Get("/meals/{id}/edit", mealsHandler.HandleEdit)
	r.Get("/meals/{id}/scale", mealsHandler.HandleScale)
	r.Get("/meals/{id}/cook", mealsHandler.HandleCook)
	r.Put("/meals/{id}", mealsHandler.HandleUpdate)
	r.Post("/meals/{id}", mealsHandler.HandleUpdate) // fallback for non-HTMX browsers
	r.Delete("/meals/{id}", mealsHandler.HandleDelete)
	r.Post("/meals/{id}/duplicate", duplicateHandler.HandleDuplicate)
	r.Get("/meals/{id}/feedback", feedbackHandler.HandleSection)
	r.Post("/meals/{id}/feedback", feedbackHandler.HandleSubmit)
	r.Post("/meals/{id}/fork", feedbackHandler.HandleFork)
	r.Post("/meals/{id}/add-to-shopping", shoppingWebhookHandler.HandleAddToShoppingList)

	// HTMX component partials
	r.Get("/components/ingredient-row", mealsHandler.HandleIngredientRow)
	r.Get("/components/instruction-row", mealsHandler.HandleInstructionRow)
	r.Get("/components/source-row", mealsHandler.HandleSourceRow)
	r.Post("/components/source-type-fields", mealsHandler.HandleSourceTypeFields)

	// Search
	r.Get("/search", searchHandler.HandleSearch)

	// Recipe URL scraping
	r.Post("/scrape", scrapeHandler.HandleScrape)

	// Links shared from other apps
	r.Get("/share", shareHandler.HandleShare)
	r.Post("/share", shareHandler.HandleImport)
	r.Get("/share/setup", shareHandler.HandleSetup)

	// Random meal (must be before /meals/{id})
	r.Get("/meals/random", randomHandler.HandleRandom)

	// Export / import (must be before /meals/{id})
	r.Get("/meals/export", exportHandler.HandleExport)
	r.Get("/meals/import", exportHandler.HandleImportPage)
	r.Post("/meals/import", exportHandler.HandleImport)

	// Pending proposals (count must be before /proposals/{id})
	r.Get("/proposals", proposalsHandler.HandleList)
	r.Get("/proposals/count", proposalsHandler.HandleCount)
	r.Get("/proposals/{id}", proposalsHandler.HandleReview)
	r.Post("/proposals/{id}/update", proposalsHandler.HandleUpdate)
	r.Post("/proposals/{id}/fork", proposalsHandler.HandleFork)
	r.Post("/proposals/{id}/import", proposalsHandler.HandleImport)
	r.Post("/proposals/{id}/shopping", proposalsHandler.HandleShoppingApprove)
	r.Post("/proposals/{id}/discard", proposalsHandler.HandleDiscard)

	// Meal plan calendar
	r.Get("/plan", planHandler.HandleWeek)
	r.Get("/plan/assign", planHandler.HandleAssignModal)
	r.Get("/plan/add-to-plan", planHandler.HandleAddToPlanModal)
	r.Post("/plan", planHandler.HandleAssign)
	r.Delete("/plan/{id}", planHandler.HandleRemove)

	// JSON API (for Home Assistant integration)
	r.Get("/api/plan/week", apiHandler.HandlePlanWeek)
	r.Get("/api/meals", apiHandler.HandleMeals)

	// Shopping list
	if cfg.ShoppingList {
		r.Get("/shopping", shoppingHandler.HandleList)
		r.Post("/shopping/extras", shoppingHandler.HandleAddExtra)
		r.Post("/shopping/extras/{id}/toggle", shoppingHandler.HandleToggleExtra)
		r.Delete("/shopping/extras/{id}", shoppingHandler.HandleRemoveExtra)
	}

	// Cook log
	r.Post("/meals/{id}/cooked", cookedHandler.HandleMarkCooked)

	// Inline rating
	r.Post("/meals/{id}/rating", mealsHandler.HandleRating)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		handlers.RespondNotFound(w, r, cfg.BasePath)
	})

	return r
}
