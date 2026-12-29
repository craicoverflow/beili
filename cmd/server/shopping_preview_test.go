package main

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/ourgroceries/ourgroceriestest"
	"github.com/craicoverflow/beili/internal/store"
)

func TestShoppingPageMatchesPreview(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	meals, plans := store.NewMealStore(database), store.NewPlanStore(database)

	four, eight := 4, 8
	curry := &models.Meal{Name: "Curry", Servings: &four, Ingredients: []string{"2 onions", "1½ tbsp olive oil", "400g can tomatoes", "Salt"}}
	soup := &models.Meal{Name: "Soup", Ingredients: []string{"1 onion, chopped", "1 kg carrots", "2 cloves garlic", "salt"}}
	outside := &models.Meal{Name: "Outside", Ingredients: []string{"9 eggs"}}
	for _, m := range []*models.Meal{curry, soup, outside} {
		if err := meals.Create(ctx, m, nil); err != nil {
			t.Fatalf("Create %q: %v", m.Name, err)
		}
	}
	// 2025-W16 runs from Monday 14 to Sunday 20 April.
	for _, e := range []models.MealPlanEntry{
		{Date: "2025-04-13", MealType: models.MealTypeDinner, MealID: &outside.ID},
		{Date: "2025-04-14", MealType: models.MealTypeDinner, MealID: &curry.ID, Servings: &eight},
		{Date: "2025-04-15", MealType: models.MealTypeDinner, MealID: &curry.ID, IsLeftover: true},
		{Date: "2025-04-16", MealType: models.MealTypeDinner, CustomMeal: "Takeaway"},
		{Date: "2025-04-20", MealType: models.MealTypeLunch, MealID: &soup.ID},
		{Date: "2025-04-21", MealType: models.MealTypeDinner, MealID: &outside.ID},
	} {
		if err := plans.SetEntry(ctx, &e); err != nil {
			t.Fatalf("SetEntry: %v", err)
		}
	}

	fake := ourgroceriestest.New()
	t.Cleanup(fake.Close)
	cfg := config.Config{
		MCPToken: testToken, ShoppingList: true,
		OurGroceriesEmail: "shopper@example.com", OurGroceriesPassword: "secret", OurGroceriesListID: "list-1",
	}
	og := ourgroceries.NewWithBaseURL(fake.URL, cfg.OurGroceriesEmail, cfg.OurGroceriesPassword, 5*time.Second)
	h := newHandler(cfg, meals, plans, store.NewShoppingExtrasStore(database), store.NewProposalStore(database), nil, nil, og)

	page := serve(h, get("/shopping?week=2025-W16"))
	if page.Code != http.StatusOK {
		t.Fatalf("page: got %d; body %s", page.Code, page.Body)
	}
	var onPage []string
	for _, m := range regexp.MustCompile(`<span class="text-sm text-ui-subtext leading-snug">([^<]*)</span>`).FindAllStringSubmatch(page.Body.String(), -1) {
		onPage = append(onPage, html.UnescapeString(m[1]))
	}

	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"preview_shopping_list","arguments":{"start_date":"2025-04-14","end_date":"2025-04-20"}}}`))
	r.Header = mcpRequest("/mcp").Header
	w := serve(h, r)
	var res struct {
		Result struct {
			StructuredContent struct {
				Items []struct {
					Name   string `json:"name"`
					Needed string `json:"needed"`
				} `json:"items"`
				ListChecked bool `json:"list_checked"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	var fromTool []string
	for _, it := range res.Result.StructuredContent.Items {
		line := it.Name
		if it.Needed != "" {
			line += " (" + it.Needed + ")"
		}
		fromTool = append(fromTool, line)
	}

	// Spelled out, so that two empty or equally wrong lists cannot pass.
	want := []string{"Onions (5)", "Olive oil (45ml)", "Tomatoes (2 x 400g can)", "Salt", "Carrots (1kg)", "Garlic (2 cloves)"}
	if !slices.Equal(onPage, want) {
		t.Errorf("page: got %q, want %q", onPage, want)
	}
	if !slices.Equal(fromTool, onPage) {
		t.Errorf("tool: got %q, page shows %q", fromTool, onPage)
	}
	// The server hands the app's OurGroceries client to the MCP tools.
	if !res.Result.StructuredContent.ListChecked {
		t.Errorf("list_checked is false: %s", w.Body)
	}
}
