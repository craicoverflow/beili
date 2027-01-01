package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/config"
)

// The page holds a phone and a desktop copy of each slot. A change made in one
// must come back addressed to that one, and update the other out of band.
func TestPlanCellsUpdateBothLayouts(t *testing.T) {
	f := newShoppingFixture(t)
	meal := f.recipe("Curry")
	h := NewPlanHandler(f.plans, f.meals, config.Config{})
	router := chi.NewRouter()
	router.Get("/plan", h.HandleWeek)
	router.Post("/plan", h.HandleAssign)
	router.Delete("/plan/{id}", h.HandleRemove)
	do := func(r *http.Request) string {
		t.Helper()
		r.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", r.Method, r.URL, w.Code, w.Body)
		}
		return w.Body.String()
	}

	page := do(httptest.NewRequest(http.MethodGet, "/plan?start=2025-04-16", nil))
	for _, id := range []string{`id="cell-2025-04-16-dinner"`, `id="m-cell-2025-04-16-dinner"`, `id="cell-2025-04-14-dinner"`, `id="m-cell-2025-04-22-dinner"`} {
		if n := strings.Count(page, id); n != 1 {
			t.Errorf("page has %d of %s, want 1", n, id)
		}
	}

	for view, want := range map[string][2]string{
		"mobile": {`<div id="m-cell-2025-04-16-dinner"`, `<div id="cell-2025-04-16-dinner"`},
		"":       {`<div id="cell-2025-04-16-dinner"`, `<div id="m-cell-2025-04-16-dinner"`},
	} {
		form := url.Values{"date": {"2025-04-16"}, "meal_type": {"dinner"}, "meal_id": {*meal}, "extra_days": {"1"}, "view": {view}}
		r := httptest.NewRequest(http.MethodPost, "/plan", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		body := do(r)
		if !strings.HasPrefix(body, want[0]) {
			t.Errorf("view %q: response starts %.60q, want %s", view, body, want[0])
		}
		// The other copy, and both copies of the leftovers.
		if n := strings.Count(body, `hx-swap-oob="outerHTML"`); n != 3 || !strings.Contains(body, want[1]) {
			t.Errorf("view %q: %d out-of-band cells, want 3 including %s", view, n, want[1])
		}

		_, after, _ := strings.Cut(body, `hx-delete="`)
		remove, _, _ := strings.Cut(after, `"`)
		body = do(httptest.NewRequest(http.MethodDelete, strings.ReplaceAll(remove, "&amp;", "&"), nil))
		if !strings.HasPrefix(body, want[0]) || !strings.Contains(body, want[1]) || strings.Contains(body, "Curry") {
			t.Errorf("view %q: removing returned %s", view, body)
		}
	}
}
