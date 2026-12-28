package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/mcpserver"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

// testServer sends JSON-RPC requests over HTTP to an MCP handler backed by a
// real SQLite database.
type testServer struct {
	t         *testing.T
	meals     *store.MealStore
	proposals *store.ProposalStore
	url       string
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	return newTestServerWith(t, config.Config{MCPToken: testToken})
}

func newTestServerWith(t *testing.T, cfg config.Config) *testServer {
	t.Helper()
	database, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	meals := store.NewMealStore(database)
	proposals := store.NewProposalStore(database)
	srv := httptest.NewServer(mcpserver.NewHandler(cfg, meals, proposals))
	t.Cleanup(srv.Close)
	return &testServer{t: t, meals: meals, proposals: proposals, url: srv.URL + "/mcp"}
}

func (s *testServer) create(meal models.Meal, sources ...models.Source) *models.Meal {
	s.t.Helper()
	if err := s.meals.Create(context.Background(), &meal, sources); err != nil {
		s.t.Fatalf("Create %q: %v", meal.Name, err)
	}
	return &meal
}

// rpc decodes the result of a JSON-RPC call into out, failing the test on any
// HTTP or protocol error.
func (s *testServer) rpc(method string, params, out any) {
	s.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		s.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, s.url, strings.NewReader(string(body)))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+testToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()

	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&resp); err != nil {
		s.t.Fatalf("%s: decode response (HTTP %d): %v", method, res.StatusCode, err)
	}
	if res.StatusCode != http.StatusOK || resp.Error != nil {
		s.t.Fatalf("%s: HTTP %d, error %s", method, res.StatusCode, resp.Error)
	}
	if err := json.Unmarshal(resp.Result, out); err != nil {
		s.t.Fatalf("%s: decode result %s: %v", method, resp.Result, err)
	}
}

type toolResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
}

func (s *testServer) callTool(name string, args map[string]any) toolResult {
	s.t.Helper()
	var res toolResult
	s.rpc("tools/call", map[string]any{"name": name, "arguments": args}, &res)
	return res
}

type listResult struct {
	Recipes []map[string]any `json:"recipes"`
	HasMore bool             `json:"has_more"`
}

func (r listResult) names() []string {
	names := []string{}
	for _, m := range r.Recipes {
		names = append(names, m["name"].(string))
	}
	slices.Sort(names)
	return names
}

func (s *testServer) list(args map[string]any) listResult {
	s.t.Helper()
	res := s.callTool("list_recipes", args)
	if res.IsError {
		s.t.Fatalf("list_recipes(%v): tool error %+v", args, res.Content)
	}
	var out listResult
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		s.t.Fatal(err)
	}
	return out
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
	newTestServer(t).rpc("tools/list", map[string]any{}, &got)

	required := map[string][]string{}
	for _, tool := range got.Tools {
		required[tool.Name] = tool.InputSchema.Required
		// Only the tools that file proposals may claim to write.
		if wantReadOnly := !strings.HasPrefix(tool.Name, "propose_"); tool.Annotations.ReadOnlyHint != wantReadOnly {
			t.Errorf("%s: readOnlyHint = %v, want %v", tool.Name, tool.Annotations.ReadOnlyHint, wantReadOnly)
		}
		if tool.Description == "" {
			t.Errorf("%s: no description", tool.Name)
		}
	}
	want := map[string][]string{"list_recipes": nil, "get_recipe": {"id"}, "propose_edit": {"id", "summary"}}
	if !reflect.DeepEqual(required, want) {
		t.Errorf("tools and their required inputs: got %v, want %v", required, want)
	}
}

func TestListRecipes_Categories(t *testing.T) {
	s := newTestServer(t)
	for _, c := range models.AllCategories {
		s.create(models.Meal{Name: string(c), Category: c, MealTypes: models.MealTypes{models.MealTypeSnack}})
	}
	s.create(models.Meal{Name: "roast", Category: models.CategoryMain, MealTypes: models.MealTypes{models.MealTypeDinner}})

	tests := []struct {
		args map[string]any
		want []string
	}{
		{nil, []string{"baking", "drink", "main", "roast", "toddler"}},
		{map[string]any{"category": "toddler"}, []string{"toddler"}},
		{map[string]any{"meal_type": "dinner"}, []string{"roast"}},
	}
	for _, tt := range tests {
		if got := s.list(tt.args).names(); !slices.Equal(got, tt.want) {
			t.Errorf("list_recipes(%v): got %v, want %v", tt.args, got, tt.want)
		}
	}
}

func TestListRecipes_Search(t *testing.T) {
	s := newTestServer(t)
	for _, name := range []string{"Shepherd's pie", "Mac & cheese", "Sweet-and-sour pork"} {
		s.create(models.Meal{Name: name})
	}
	tests := []struct {
		query string
		want  []string
	}{
		{"shepherd's pie", []string{"Shepherd's pie"}},
		{"mac & cheese", []string{"Mac & cheese"}},
		{"sweet-and-sour", []string{"Sweet-and-sour pork"}},
		{"mac or", []string{"Mac & cheese"}},
		{`"mac`, []string{"Mac & cheese"}},
		{"(mac", []string{"Mac & cheese"}},
		{"or", []string{}},
		{"&", []string{}},
	}
	for _, tt := range tests {
		got := s.list(map[string]any{"query": tt.query})
		if !slices.Equal(got.names(), tt.want) {
			t.Errorf("query %q: got %v, want %v", tt.query, got.names(), tt.want)
		}
		if got.Recipes == nil {
			t.Errorf("query %q: recipes is null, want an array", tt.query)
		}
	}
}

func TestListRecipes_Pagination(t *testing.T) {
	s := newTestServer(t)
	for i := range 52 {
		s.create(models.Meal{Name: fmt.Sprintf("Meal %02d", i)})
	}
	tests := []struct {
		args     map[string]any
		want     int
		wantMore bool
	}{
		{nil, 20, true},
		{map[string]any{"limit": 0}, 20, true},
		{map[string]any{"limit": -1, "offset": -5}, 20, true},
		{map[string]any{"limit": 5}, 5, true},
		{map[string]any{"limit": 500}, 50, true},
		{map[string]any{"limit": 50, "offset": 2}, 50, false},
		{map[string]any{"limit": 50, "offset": 50}, 2, false},
		{map[string]any{"offset": 100}, 0, false},
	}
	for _, tt := range tests {
		got := s.list(tt.args)
		if len(got.Recipes) != tt.want || got.HasMore != tt.wantMore {
			t.Errorf("list_recipes(%v): got %d recipes, has_more %v; want %d, %v",
				tt.args, len(got.Recipes), got.HasMore, tt.want, tt.wantMore)
		}
	}

	first, second := s.list(map[string]any{"limit": 2}), s.list(map[string]any{"limit": 2, "offset": 2})
	for _, name := range second.names() {
		if slices.Contains(first.names(), name) {
			t.Errorf("%q is on both pages", name)
		}
	}
}

func TestListRecipes_Summary(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()
	ten, four := 10, 4
	parent := s.create(models.Meal{
		Name: "Curry", Category: models.CategoryMain, Cuisine: "Indian", PrepTime: &ten, Servings: &four,
		MealTypes: models.MealTypes{models.MealTypeDinner},
	})
	if err := s.meals.CreateFork(ctx, parent.ID, &models.Meal{Name: "Curry v2"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.meals.UpsertUserRating(ctx, parent.ID, "u1", 4); err != nil {
		t.Fatal(err)
	}
	if err := s.meals.LogCooked(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}

	for _, m := range s.list(nil).Recipes {
		if m["id"] != parent.ID {
			// Unrated is null, not a rating of 0.
			if m["version"] != 2.0 || m["superseded"] != false || m["average_rating"] != nil {
				t.Errorf("fork: got %v", m)
			}
			continue
		}
		if m["last_cooked"] == nil {
			t.Error("last_cooked is null for a cooked recipe")
		}
		delete(m, "last_cooked")
		want := map[string]any{
			"id": parent.ID, "name": "Curry", "category": "main", "meal_types": []any{"dinner"}, "cuisine": "Indian",
			"prep_time": 10.0, "cook_time": nil, "servings": 4.0, "average_rating": 4.0, "version": 1.0, "superseded": true,
		}
		if !reflect.DeepEqual(m, want) {
			t.Errorf("parent:\n got %v\nwant %v", m, want)
		}
	}
}

func TestGetRecipe(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	original := s.create(models.Meal{Name: "Stew"})
	fork := &models.Meal{
		Name: "Stew v2", Description: "Thicker", Ingredients: models.StringList{"500 g beef"},
		Instructions: models.StringList{"Brown the beef"}, Notes: "Freezes well",
	}
	source := models.Source{
		Type: models.SourceTypeBook, Title: "Irish Food", URL: "https://example.com/stew",
		PageReference: "p. 47", Notes: "Hardback",
	}
	if err := s.meals.CreateFork(ctx, original.ID, fork, []models.Source{source}); err != nil {
		t.Fatal(err)
	}
	if err := s.meals.CreateFork(ctx, fork.ID, &models.Meal{Name: "Stew v3"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, note := range []struct{ mealID, body string }{
		{original.ID, "too thin"}, {fork.ID, "too salty"}, {original.ID, "added later"},
	} {
		if _, err := s.meals.AddFeedback(ctx, note.mealID, note.body); err != nil {
			t.Fatal(err)
		}
	}

	type recipe struct {
		Name          string   `json:"name"`
		Description   string   `json:"description"`
		Ingredients   []string `json:"ingredients"`
		Instructions  []string `json:"instructions"`
		Notes         string   `json:"notes"`
		AverageRating *float64 `json:"average_rating"`
		Version       int      `json:"version"`
		ParentMealID  *string  `json:"parent_meal_id"`
		ForkCount     int      `json:"fork_count"`
		Sources       []struct {
			Type, Title, URL, Notes string
			PageReference           string `json:"page_reference"`
		} `json:"sources"`
		CookingNotes []struct {
			MealID string `json:"meal_id"`
			Body   string `json:"body"`
		} `json:"cooking_notes"`
	}
	get := func(id string) (r recipe) {
		t.Helper()
		res := s.callTool("get_recipe", map[string]any{"id": id})
		if res.IsError {
			t.Fatalf("get_recipe: tool error %+v", res.Content)
		}
		if err := json.Unmarshal(res.StructuredContent, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	got := get(original.ID)
	if got.Version != 1 || got.ParentMealID != nil || got.ForkCount != 1 {
		t.Errorf("original: version %d, parent %v, forks %d", got.Version, got.ParentMealID, got.ForkCount)
	}
	if got.Ingredients == nil || got.Sources == nil {
		t.Error("original: empty lists are null, want arrays")
	}

	got = get(fork.ID)
	if got.Version != 2 || got.ParentMealID == nil || *got.ParentMealID != original.ID || got.ForkCount != 1 {
		t.Errorf("fork: version %d, parent %v, forks %d", got.Version, got.ParentMealID, got.ForkCount)
	}
	if got.Name != "Stew v2" || got.Description != "Thicker" || got.Notes != "Freezes well" || got.AverageRating != nil ||
		!slices.Equal(got.Ingredients, fork.Ingredients) || !slices.Equal(got.Instructions, fork.Instructions) {
		t.Errorf("fork fields: %+v", got)
	}
	if len(got.Sources) != 1 {
		t.Fatalf("sources: got %d, want 1", len(got.Sources))
	}
	if src := got.Sources[0]; src.Type != "book" || src.Title != source.Title || src.URL != source.URL ||
		src.PageReference != source.PageReference || src.Notes != source.Notes {
		t.Errorf("source: got %+v, want %+v", src, source)
	}
	var notes []string
	for _, n := range got.CookingNotes {
		notes = append(notes, n.Body)
	}
	if want := []string{"too thin", "too salty", "added later"}; !slices.Equal(notes, want) {
		t.Errorf("cooking notes: got %v, want %v", notes, want)
	}
	if got.CookingNotes[0].MealID != original.ID {
		t.Errorf("first note's meal_id: got %q, want the original", got.CookingNotes[0].MealID)
	}
}

func TestGetRecipe_UnknownIDIsToolError(t *testing.T) {
	s := newTestServer(t)
	for _, id := range []string{"nope", ""} {
		res := s.callTool("get_recipe", map[string]any{"id": id})
		if !res.IsError {
			t.Errorf("id %q: isError is false", id)
		}
		if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "no recipe") {
			t.Errorf("id %q: unclear message %+v", id, res.Content)
		}
	}
}
