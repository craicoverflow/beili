package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/config"
	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

func cookPage(t *testing.T, meal models.Meal, query string, htmx bool) *httptest.ResponseRecorder {
	t.Helper()
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	s := store.NewMealStore(db)
	if err := s.Create(context.Background(), &meal, nil); err != nil {
		t.Fatalf("create meal: %v", err)
	}
	h := NewMealsHandler(s, config.Config{BasePath: "/ingress"})
	r := chi.NewRouter()
	r.Get("/meals/{id}/cook", h.HandleCook)

	req := httptest.NewRequest(http.MethodGet, "/meals/"+meal.ID+"/cook"+query, nil)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func stew() models.Meal {
	four := 4
	return models.Meal{
		Name:         "Stew",
		Category:     models.CategoryMain,
		Servings:     &four,
		Ingredients:  models.StringList{"400 g carrots, sliced", "Salt <b>"},
		Instructions: models.StringList{"Fry the carrots, for 10 minutes.", "Eat <script>alert(1)</script>."},
	}
}

func TestHandleCook(t *testing.T) {
	rec := cookPage(t, stew(), "", true)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, want := range []string{
		`data-show-ingredients="0">carrots</button>, for <button`, // no space before the comma
		`data-start-timer="600">10 minutes</button>.`,
		"Step 1 of 2",
		"4 servings",
		">400 g</span>",
		">sliced</p>",
		"Eat &lt;script&gt;",
		`hx-get="/ingress/meals/`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not contain %q", want)
		}
	}
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "<html") {
		t.Error("want an escaped fragment for an htmx request")
	}
}

func TestHandleCook_ScalesToServings(t *testing.T) {
	tests := []struct{ query, want string }{
		{"?servings=8", ">800 g</span>"},
		{"?servings=undefined", ">400 g</span>"},
		{"?servings=-1", ">400 g</span>"},
		{"?servings=100000", "100 servings"},
	}
	for _, tt := range tests {
		if body := cookPage(t, stew(), tt.query, true).Body.String(); !strings.Contains(body, tt.want) {
			t.Errorf("%s: page does not contain %q", tt.query, tt.want)
		}
	}
}

func TestHandleCook_FullPageUsesHashedAssets(t *testing.T) {
	body := cookPage(t, stew(), "", false).Body.String()
	for _, want := range []string{"<title>Cooking Stew", "/ingress/static/app.js?v=", "/ingress/static/app.css?v="} {
		if !strings.Contains(body, want) {
			t.Errorf("page does not contain %q", want)
		}
	}
}

func TestHandleCook_NoServingsOrIngredients(t *testing.T) {
	m := stew()
	m.Servings, m.Ingredients = nil, nil
	rec := cookPage(t, m, "?servings=8", true)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "servings</span>") {
		t.Errorf("status = %d, want a page without servings", rec.Code)
	}
}

func TestHandleCook_NoStepsGoesToRecipe(t *testing.T) {
	m := stew()
	m.Instructions = models.StringList{" "}
	rec := cookPage(t, m, "", false)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/ingress/meals/") {
		t.Errorf("got %d to %q, want a redirect to the recipe", rec.Code, rec.Header().Get("Location"))
	}
}
