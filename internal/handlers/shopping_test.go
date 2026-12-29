package handlers

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/config"
	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/shopping"
	"github.com/craicoverflow/beili/internal/store"
)

// shoppingFixture is the Shopping page over a real temporary database.
type shoppingFixture struct {
	t     *testing.T
	meals *store.MealStore
	plans *store.PlanStore
	h     *ShoppingHandler
}

func newShoppingFixture(t *testing.T) *shoppingFixture {
	t.Helper()
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := &shoppingFixture{t: t, meals: store.NewMealStore(db), plans: store.NewPlanStore(db)}
	f.h = NewShoppingHandler(f.plans, f.meals, store.NewShoppingExtrasStore(db), nil, config.Config{})
	return f
}

// recipe creates a meal for four.
func (f *shoppingFixture) recipe(name string, ingredients ...string) *string {
	f.t.Helper()
	four := 4
	m := &models.Meal{Name: name, MealTypes: models.MealTypes{models.MealTypeDinner}, Servings: &four, Ingredients: ingredients}
	if err := f.meals.Create(context.Background(), m, nil); err != nil {
		f.t.Fatalf("create meal: %v", err)
	}
	return &m.ID
}

func (f *shoppingFixture) plan(e models.MealPlanEntry) {
	f.t.Helper()
	e.MealType = models.MealTypeDinner
	if err := f.plans.SetEntry(context.Background(), &e); err != nil {
		f.t.Fatalf("set entry: %v", err)
	}
}

// page renders 14 to 20 April 2025.
func (f *shoppingFixture) page() string {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/shopping?week=2025-W16", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	f.h.HandleList(rec, req)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("status = %d, body %q", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// shoppingLineRe matches one line of the list: its key, text and meals.
var shoppingLineRe = regexp.MustCompile(`data-key="([^"]*)"[^>]*>\s*<div[^>]*>\s*<span[^>]*>([^<]*)</span>\s*<span[^>]*>([^<]*)</span>`)

type shoppingLine struct{ key, meals string }

// lines returns the page's lines by their text, and the texts in page order.
func shoppingLines(body string) (map[string]shoppingLine, []string) {
	byText := map[string]shoppingLine{}
	var texts []string
	for _, m := range shoppingLineRe.FindAllStringSubmatch(body, -1) {
		text := html.UnescapeString(m[2])
		byText[text] = shoppingLine{key: html.UnescapeString(m[1]), meals: html.UnescapeString(m[3])}
		texts = append(texts, text)
	}
	return byText, texts
}

func TestShoppingPageShowsCombinedList(t *testing.T) {
	f := newShoppingFixture(t)
	chilli := f.recipe("Chilli", "500 g mince", "1 onion")
	pie := f.recipe("Pie", "2 onions, diced")
	six := 6
	f.plan(models.MealPlanEntry{Date: "2025-04-14", MealID: chilli})
	f.plan(models.MealPlanEntry{Date: "2025-04-15", MealID: chilli, IsLeftover: true})
	f.plan(models.MealPlanEntry{Date: "2025-04-16", MealID: pie})
	f.plan(models.MealPlanEntry{Date: "2025-04-20", MealID: chilli, Servings: &six})
	f.plan(models.MealPlanEntry{Date: "2025-04-21", MealID: chilli}) // next week

	body := f.page()
	lines, texts := shoppingLines(body)

	monday := time.Date(2025, 4, 14, 0, 0, 0, 0, time.UTC)
	list, err := shopping.ForRange(context.Background(), f.plans, f.meals, monday, monday.AddDate(0, 0, 6))
	if err != nil {
		t.Fatalf("ForRange: %v", err)
	}
	if len(texts) != len(list.Items) {
		t.Fatalf("page lines = %q, want one for each of %+v", texts, list.Items)
	}
	for i, it := range list.Items {
		want := shopping.Format(it.Name, it.Needed)
		if texts[i] != want {
			t.Errorf("line %d = %q, want %q", i, texts[i], want)
		}
		if got := lines[want].meals; got != strings.Join(it.Meals, ", ") {
			t.Errorf("meals of %q = %q, want %q", want, got, it.Meals)
		}
	}
	// The literal values, so that the comparison above cannot pass vacuously.
	if got := lines["Mince (1.25kg)"].meals; got != "Chilli" {
		t.Errorf("mince is for %q, want Chilli; lines = %q", got, texts)
	}
	if got := lines["Onion (5)"].meals; got != "Chilli, Pie" {
		t.Errorf("onion is for %q, want Chilli, Pie; lines = %q", got, texts)
	}
	for _, want := range []string{`id="shopping-total"`, `id="shopping-progress"`, `id="clear-checks-btn"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

func TestShoppingPageTickKeyFollowsAmount(t *testing.T) {
	f := newShoppingFixture(t)
	chilli := f.recipe("Chilli", "500 g mince")
	pie := f.recipe("Pie", "2 onions")
	f.plan(models.MealPlanEntry{Date: "2025-04-14", MealID: chilli})
	f.plan(models.MealPlanEntry{Date: "2025-04-15", MealID: pie})
	before, _ := shoppingLines(f.page())

	f.plan(models.MealPlanEntry{Date: "2025-04-16", MealID: chilli})
	after, _ := shoppingLines(f.page())

	mince, more, onions := before["Mince (500g)"].key, after["Mince (1kg)"].key, before["Onions (2)"].key
	if mince == "" || more == "" || onions == "" {
		t.Fatalf("missing lines: before %v, after %v", before, after)
	}
	if mince == more {
		t.Errorf("mince kept key %q when its amount changed", mince)
	}
	if got := after["Onions (2)"].key; got != onions {
		t.Errorf("unchanged onions key = %q, want %q", got, onions)
	}
	if !strings.HasPrefix(onions, "2025-W16|") {
		t.Errorf("key %q does not start with the week", onions)
	}
}

func TestShoppingPageNamesMealsWithoutIngredients(t *testing.T) {
	f := newShoppingFixture(t)
	f.plan(models.MealPlanEntry{Date: "2025-04-14", CustomMeal: "Takeaway"})
	f.plan(models.MealPlanEntry{Date: "2025-04-15", MealID: f.recipe("Toast")})

	body := f.page()
	if !strings.Contains(body, "Takeaway, Toast") {
		t.Errorf("meals without ingredients are not named: %s", body)
	}
	if strings.Contains(body, "No meals planned for this week") {
		t.Error("empty state shown although meals are planned")
	}
}

func TestShoppingPageEmptyWeek(t *testing.T) {
	if body := newShoppingFixture(t).page(); !strings.Contains(body, "No meals planned for this week") {
		t.Errorf("no empty state: %s", body)
	}
}

func TestShoppingPageEscapesIngredients(t *testing.T) {
	f := newShoppingFixture(t)
	f.plan(models.MealPlanEntry{Date: "2025-04-14", MealID: f.recipe("<script>meal", "1 <script> leaf")})

	body := f.page()
	if strings.Contains(body, "<script> leaf") || strings.Contains(body, "<script>meal") {
		t.Errorf("unescaped text in page: %s", body)
	}
	if !strings.Contains(body, "&lt;script&gt; leaf (1)") {
		t.Errorf("escaped ingredient missing: %s", body)
	}
}
