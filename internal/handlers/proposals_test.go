package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/config"
	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/layout"
)

type proposalFixture struct {
	router    http.Handler
	db        *sql.DB
	meals     *store.MealStore
	proposals *store.ProposalStore
}

func newProposalFixture(t *testing.T) *proposalFixture {
	t.Helper()
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	f := &proposalFixture{db: db, meals: store.NewMealStore(db), proposals: store.NewProposalStore(db)}
	h := NewProposalsHandler(f.proposals, f.meals, config.Config{BasePath: "/base"})
	r := chi.NewRouter()
	r.Get("/proposals", h.HandleList)
	r.Get("/proposals/count", h.HandleCount)
	r.Post("/proposals/{id}/discard", h.HandleDiscard)
	f.router = r
	return f
}

func (f *proposalFixture) meal(t *testing.T, name string) *models.Meal {
	t.Helper()
	m := &models.Meal{Name: name, MealTypes: models.MealTypes{models.MealTypeDinner}}
	if err := f.meals.Create(context.Background(), m, nil); err != nil {
		t.Fatal(err)
	}
	return m
}

// add creates a proposal and dates it, so ordering and dates are deterministic.
func (f *proposalFixture) add(t *testing.T, p *models.Proposal, payload any, created time.Time) *models.Proposal {
	t.Helper()
	if err := p.SetPayload(payload); err != nil {
		t.Fatal(err)
	}
	if err := f.proposals.Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE proposals SET created_at = ? WHERE id = ?`, created, p.ID); err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *proposalFixture) addEdit(t *testing.T, mealID, summary string, created time.Time) *models.Proposal {
	t.Helper()
	return f.add(t, &models.Proposal{Kind: models.ProposalKindEdit, MealID: &mealID, Summary: summary},
		models.EditProposalPayload{}, created)
}

func (f *proposalFixture) addImport(t *testing.T, name string, created time.Time) *models.Proposal {
	t.Helper()
	return f.add(t, &models.Proposal{Kind: models.ProposalKindImport},
		models.ImportProposalPayload{Name: name}, created)
}

func (f *proposalFixture) do(method, target string, htmx bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func day(d int) time.Time { return time.Date(2026, time.March, d, 12, 0, 0, 0, time.UTC) }

func TestProposalsCount(t *testing.T) {
	f := newProposalFixture(t)

	w := f.do(http.MethodGet, "/proposals/count", true)
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("zero proposals: status %d, body %q; want 200 and empty", w.Code, w.Body)
	}

	f.addImport(t, "Soup", day(1))
	f.addImport(t, "Stew", day(2))
	w = f.do(http.MethodGet, "/proposals/count", true)
	for _, want := range []string{`href="/base/proposals"`, `data-nav="proposals"`, "nav-link", "Pending", ">2<"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("count partial lacks %q: %s", want, w.Body)
		}
	}
}

func TestProposalsList(t *testing.T) {
	f := newProposalFixture(t)

	w := f.do(http.MethodGet, "/proposals", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Nothing pending") {
		t.Fatalf("empty list: status %d, body %s", w.Code, w.Body)
	}

	curry := f.meal(t, "Curry <script>meal</script>")
	edit := f.addEdit(t, curry.ID, "Less salt <script>summary</script>", day(1))
	imp := f.addImport(t, "Soup <script>import</script>", day(3))
	gone := f.addEdit(t, "no-such-meal", "Orphaned change", day(2))

	w = f.do(http.MethodGet, "/proposals", true)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	if strings.Contains(body, "<html") {
		t.Error("HTMX request got a full page")
	}
	if strings.Contains(body, "<script>") {
		t.Errorf("unescaped script tag: %s", body)
	}

	// Newest first: import, then the orphaned edit, then the oldest edit.
	wantInOrder := []string{
		`href="/base/proposals/` + imp.ID + `"`, "Soup &lt;script&gt;", "Import", "Mar 3, 2026",
		`href="/base/proposals/` + gone.ID + `"`, "Deleted recipe", "Edit", "Orphaned change", "Mar 2, 2026",
		`href="/base/proposals/` + edit.ID + `"`, "Curry &lt;script&gt;", "Edit", "Less salt &lt;script&gt;", "Mar 1, 2026",
	}
	rest := body
	for _, want := range wantInOrder {
		i := strings.Index(rest, want)
		if i < 0 {
			t.Fatalf("missing or out of order: %q in %s", want, body)
		}
		rest = rest[i+len(want):]
	}

	if full := f.do(http.MethodGet, "/proposals", false).Body.String(); !strings.Contains(full, "<html") {
		t.Error("plain request did not get a full page")
	}
}

func TestProposalsDiscard(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	curry := f.meal(t, "Curry")
	p := f.addEdit(t, curry.ID, "Rename it", day(1))
	other := f.addImport(t, "Soup", day(2))
	before, err := f.meals.GetByID(ctx, curry.ID, "")
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{p.ID, p.ID, "no-such-proposal"} {
		w := f.do(http.MethodPost, "/proposals/"+id+"/discard", false)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/base/proposals" {
			t.Fatalf("discard %s: status %d, location %q", id, w.Code, w.Header().Get("Location"))
		}
	}

	if _, err := f.proposals.GetByID(ctx, p.ID); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("proposal still there: %v", err)
	}
	if _, err := f.proposals.GetByID(ctx, other.ID); err != nil {
		t.Errorf("other proposal: %v", err)
	}
	after, err := f.meals.GetByID(ctx, curry.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if after.Name != before.Name || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("recipe changed: %+v", after)
	}
}

func TestProposalsNav(t *testing.T) {
	var b strings.Builder
	if err := layout.Nav("/base", nil, false).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	drawer, desktop, ok := strings.Cut(b.String(), "<nav ")
	if !ok {
		t.Fatal("no desktop nav")
	}
	loader := `hx-get="/base/proposals/count" hx-trigger="load, proposals-refresh from:body"`
	for name, part := range map[string]string{"mobile drawer": drawer, "desktop nav": desktop} {
		if !strings.Contains(part, loader) {
			t.Errorf("%s lacks the count loader", name)
		}
	}
	for _, want := range []string{"visibilitychange", "document.visibilityState === 'visible'", "'proposals-refresh'", "section === 'proposals'"} {
		if !strings.Contains(desktop, want) {
			t.Errorf("nav script lacks %q", want)
		}
	}
}
