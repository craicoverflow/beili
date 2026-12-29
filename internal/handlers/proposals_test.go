package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/config"
	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/layout"
)

type proposalFixture struct {
	router    http.Handler
	handler   *ProposalsHandler
	db        *sql.DB
	meals     *store.MealStore
	proposals *store.ProposalStore
}

func newProposalFixture(t *testing.T) *proposalFixture {
	t.Helper()
	return newProposalFixtureWith(t, config.Config{BasePath: "/base"}, nil)
}

func newProposalFixtureWith(t *testing.T, cfg config.Config, og *ourgroceries.Client) *proposalFixture {
	t.Helper()
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	f := &proposalFixture{db: db, meals: store.NewMealStore(db), proposals: store.NewProposalStore(db)}
	h := NewProposalsHandler(f.proposals, f.meals, store.NewPlanStore(db), og, cfg)
	r := chi.NewRouter()
	r.Get("/proposals", h.HandleList)
	r.Get("/proposals/count", h.HandleCount)
	r.Post("/proposals/{id}/discard", h.HandleDiscard)
	r.Get("/proposals/{id}", h.HandleReview)
	r.Post("/proposals/{id}/update", h.HandleUpdate)
	r.Post("/proposals/{id}/fork", h.HandleFork)
	r.Post("/proposals/{id}/import", h.HandleImport)
	r.Post("/proposals/{id}/shopping", h.HandleShoppingApprove)
	f.router, f.handler = r, h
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

func ptr[T any](v T) *T { return &v }

// fullMeal is a recipe with everything an update must keep.
func (f *proposalFixture) fullMeal(t *testing.T) *models.Meal {
	t.Helper()
	ctx := context.Background()
	m := &models.Meal{
		Name:         "Curry",
		Description:  "Old description",
		MealTypes:    models.MealTypes{models.MealTypeDinner},
		PrepTime:     ptr(10),
		Servings:     ptr(5),
		Ingredients:  models.StringList{"500 g chicken thighs", "1 onion, cut into 8 wedges", "60 ml soy sauce"},
		Instructions: models.StringList{"Fry.", "Simmer."},
		ImageURL:     "https://example.com/curry.jpg",
	}
	sources := []models.Source{{Type: models.SourceTypeURL, Title: "Blog", URL: "https://example.com/curry"}}
	if err := f.meals.Create(ctx, m, sources); err != nil {
		t.Fatal(err)
	}
	if _, err := f.meals.AddFeedback(ctx, m.ID, "too salty"); err != nil {
		t.Fatal(err)
	}
	if err := f.meals.LogCooked(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.meals.UpsertUserRating(ctx, m.ID, "u1", 4); err != nil {
		t.Fatal(err)
	}
	entry := &models.MealPlanEntry{Date: "2026-03-02", MealType: models.MealTypeDinner, MealID: &m.ID}
	if err := store.NewPlanStore(f.db).SetEntry(ctx, entry); err != nil {
		t.Fatal(err)
	}
	return f.load(t, m.ID)
}

func (f *proposalFixture) load(t *testing.T, id string) *models.Meal {
	t.Helper()
	m, err := f.meals.GetByID(context.Background(), id, "u1")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *proposalFixture) propose(t *testing.T, m *models.Meal, summary string, payload models.EditProposalPayload) *models.Proposal {
	t.Helper()
	return f.add(t, &models.Proposal{
		Kind: models.ProposalKindEdit, MealID: &m.ID, BaseUpdatedAt: ptr(m.UpdatedAt), Summary: summary,
	}, payload, day(1))
}

func (f *proposalFixture) approve(id, action string, seen time.Time) *httptest.ResponseRecorder {
	form := url.Values{"base_updated_at": {seen.UTC().Format(time.RFC3339Nano)}}
	return post(f.router, "/proposals/"+id+"/"+action, form)
}

func (f *proposalFixture) mealCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM meals`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// touch changes a recipe behind a proposal's back.
func (f *proposalFixture) touch(t *testing.T, id, name string) {
	t.Helper()
	m := f.load(t, id)
	m.Name = name
	if err := f.meals.Update(context.Background(), m, m.Sources); err != nil {
		t.Fatal(err)
	}
}

func wantAll(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q: %s", want, body)
		}
	}
}

const (
	staleOnLoadText   = "changed after this suggestion was made"
	staleOnSubmitText = "Nothing was saved"
	reorderText       = "order changed"
)

func TestEditProposalReview(t *testing.T) {
	f := newProposalFixture(t)
	m := f.fullMeal(t)
	p := f.propose(t, m, "Less salt <script>summary</script>", models.EditProposalPayload{
		Name:         ptr("Curry <script>name</script>"),
		Description:  ptr(""),
		Category:     ptr(models.CategoryBaking),
		MealTypes:    &models.MealTypes{models.MealTypeLunch},
		Cuisine:      ptr("Thai"),
		CookTime:     ptr(25),
		Servings:     ptr(4),
		Notes:        ptr("Use less <script>notes</script>"),
		Clear:        []string{"prep_time"},
		Ingredients:  &models.StringList{"500 g chicken thighs", "1 onion, cut into 8 wedges", "40 ml soy sauce <script>i</script>"},
		Instructions: &models.StringList{"Fry.", "Simmer 20 minutes."},
	})

	w := f.do(http.MethodGet, "/proposals/"+p.ID, false)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	wantAll(t, body, "<html", "Less salt &lt;script&gt;",
		"Curry &lt;script&gt;", "Old description", "(cleared)", "(none)", "baking", "Lunch", "Thai", "25 min", "10 min",
		"Use less &lt;script&gt;", "60 ml soy sauce", "40 ml soy sauce &lt;script&gt;", "Simmer 20 minutes.",
		"Ingredients", "Instructions", "Update recipe", "Save as new version", "Discard",
		`action="/base/proposals/`+p.ID+`/update"`,
		`formaction="/base/proposals/`+p.ID+`/fork"`,
		`action="/base/proposals/`+p.ID+`/discard"`,
		`value="`+m.UpdatedAt.UTC().Format(time.RFC3339Nano)+`"`)
	if strings.Contains(body, "<script>summary") || strings.Contains(body, "<script>name") ||
		strings.Contains(body, "<script>notes") || strings.Contains(body, "<script>i<") {
		t.Errorf("unescaped script tag: %s", body)
	}
	if strings.Index(body, "Less salt") > strings.Index(body, "60 ml soy sauce") {
		t.Error("summary is not above the diff")
	}
	for _, absent := range []string{staleOnLoadText, staleOnSubmitText, reorderText} {
		if strings.Contains(body, absent) {
			t.Errorf("unexpected %q", absent)
		}
	}

	if w := f.do(http.MethodGet, "/proposals/no-such-proposal", false); w.Code != http.StatusNotFound {
		t.Errorf("missing proposal: status %d", w.Code)
	}
}

func TestEditProposalReorderOnly(t *testing.T) {
	f := newProposalFixture(t)
	m := f.fullMeal(t)
	reordered := models.StringList{"60 ml soy sauce", "500 g chicken thighs", "1 onion, cut into 8 wedges"}
	p := f.propose(t, m, "Reorder", models.EditProposalPayload{Ingredients: &reordered})

	body := f.do(http.MethodGet, "/proposals/"+p.ID, false).Body.String()
	wantAll(t, body, reorderText)
	rest := body
	for _, line := range reordered {
		i := strings.Index(rest, line)
		if i < 0 {
			t.Fatalf("new order not shown, missing %q: %s", line, body)
		}
		rest = rest[i+len(line):]
	}
}

func TestEditProposalUpdate(t *testing.T) {
	f := newProposalFixture(t)
	before := f.fullMeal(t)
	lines := models.StringList{"400 g tofu", "1 onion, cut into 8 wedges"}
	p := f.propose(t, before, "Veggie", models.EditProposalPayload{Ingredients: &lines})

	for i, wantLocation := range []string{"/base/meals/" + before.ID, "/base/proposals"} {
		w := f.approve(p.ID, "update", before.UpdatedAt)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != wantLocation {
			t.Fatalf("post %d: status %d, location %q", i, w.Code, w.Header().Get("Location"))
		}
	}

	after := f.load(t, before.ID)
	if !slices.Equal(after.Ingredients, lines) {
		t.Errorf("ingredients %q", after.Ingredients)
	}
	if after.ImageURL != before.ImageURL || after.UserRating != 4 || after.LastCooked == nil ||
		len(after.Sources) != 1 || after.Sources[0].ID != before.Sources[0].ID {
		t.Errorf("lost data: %+v", after)
	}
	if notes, err := f.meals.ListFeedback(context.Background(), before.ID); err != nil || len(notes) != 1 {
		t.Errorf("feedback: %v %v", notes, err)
	}
	var planned int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM meal_plan WHERE meal_id = ?`, before.ID).Scan(&planned); err != nil || planned != 1 {
		t.Errorf("plan entries: %d %v", planned, err)
	}
	if n := f.mealCount(t); n != 1 {
		t.Errorf("%d meals", n)
	}
}

func TestEditProposalFork(t *testing.T) {
	f := newProposalFixture(t)
	parent := f.fullMeal(t)
	p := f.propose(t, parent, "Rename", models.EditProposalPayload{Name: ptr("Green curry")})

	w := f.approve(p.ID, "fork", parent.UpdatedAt)
	forkID, ok := strings.CutPrefix(w.Header().Get("Location"), "/base/meals/")
	if w.Code != http.StatusSeeOther || !ok || forkID == parent.ID {
		t.Fatalf("status %d, location %q", w.Code, w.Header().Get("Location"))
	}
	if w := f.approve(p.ID, "fork", parent.UpdatedAt); w.Header().Get("Location") != "/base/proposals" {
		t.Errorf("double post: status %d, location %q", w.Code, w.Header().Get("Location"))
	}

	fork := f.load(t, forkID)
	if fork.Name != "Green curry" || fork.ParentMealID == nil || *fork.ParentMealID != parent.ID || len(fork.Sources) != 1 {
		t.Errorf("fork: %+v", fork)
	}
	after := f.load(t, parent.ID)
	if after.Name != parent.Name || !after.UpdatedAt.Equal(parent.UpdatedAt) {
		t.Errorf("parent changed: %+v", after)
	}
	if n := f.mealCount(t); n != 2 {
		t.Errorf("%d meals", n)
	}
}

func TestEditProposalStale(t *testing.T) {
	for _, action := range []string{"update", "fork"} {
		t.Run(action, func(t *testing.T) {
			f := newProposalFixture(t)
			m := f.fullMeal(t)
			p := f.propose(t, m, "Rename", models.EditProposalPayload{Name: ptr("Green curry")})

			// The page was opened before the recipe changed.
			f.touch(t, m.ID, "Red curry")
			w := f.approve(p.ID, action, m.UpdatedAt)
			body := w.Body.String()
			if w.Code != http.StatusConflict {
				t.Fatalf("status %d: %s", w.Code, body)
			}
			current := f.load(t, m.ID)
			wantAll(t, body, staleOnSubmitText, "Red curry", "Green curry",
				`value="`+current.UpdatedAt.UTC().Format(time.RFC3339Nano)+`"`)
			if current.Name != "Red curry" || f.mealCount(t) != 1 {
				t.Errorf("something was saved: %+v", current)
			}

			load := f.do(http.MethodGet, "/proposals/"+p.ID, false).Body.String()
			wantAll(t, load, staleOnLoadText, "Red curry")

			if w := f.do(http.MethodPost, "/proposals/"+p.ID+"/discard", false); w.Code != http.StatusSeeOther {
				t.Errorf("discard: status %d", w.Code)
			}
			if _, err := f.proposals.GetByID(context.Background(), p.ID); !errors.Is(err, store.ErrProposalNotFound) {
				t.Errorf("proposal still there: %v", err)
			}
		})
	}
}

func TestEditProposalDeletedRecipe(t *testing.T) {
	f := newProposalFixture(t)
	m := f.fullMeal(t)
	p := f.propose(t, m, "Rename", models.EditProposalPayload{Name: ptr("Green curry")})
	if err := f.meals.Delete(context.Background(), m.ID); err != nil {
		t.Fatal(err)
	}

	for name, w := range map[string]*httptest.ResponseRecorder{
		"load":   f.do(http.MethodGet, "/proposals/"+p.ID, false),
		"update": f.approve(p.ID, "update", m.UpdatedAt),
		"fork":   f.approve(p.ID, "fork", m.UpdatedAt),
	} {
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d: %s", name, w.Code, body)
		}
		wantAll(t, body, "recipe has been deleted", `action="/base/proposals/`+p.ID+`/discard"`)
		if strings.Contains(body, "Update recipe") || strings.Contains(body, "Save as new version") {
			t.Errorf("%s: offers more than discard: %s", name, body)
		}
	}
}

func TestEditProposalBadTimestamp(t *testing.T) {
	f := newProposalFixture(t)
	m := f.fullMeal(t)
	p := f.propose(t, m, "Rename", models.EditProposalPayload{Name: ptr("Green curry")})
	if w := post(f.router, "/proposals/"+p.ID+"/update", url.Values{}); w.Code != http.StatusBadRequest {
		t.Errorf("status %d", w.Code)
	}
}

func (f *proposalFixture) proposeImport(t *testing.T) *models.Proposal {
	t.Helper()
	return f.add(t, &models.Proposal{Kind: models.ProposalKindImport}, models.ImportProposalPayload{
		Name: "Soup", Category: models.CategoryMain, Servings: ptr(5),
		Ingredients: []string{"1 l stock"}, Instructions: []string{"Boil."},
		Sources: models.ProposalSources{{Type: models.SourceTypeOther, URL: "https://example.com/soup"}},
	}, day(1))
}

// importForm is what the browser would post after the owner's edits.
func importForm() url.Values {
	return url.Values{
		"name": {"Better soup"}, "category": {"main"}, "servings": {"8"}, "meal_types": {"lunch"},
		"ingredients": {"2 l stock"}, "instructions": {"Boil.", "Serve."},
		"source_type_0": {"other"}, "source_url_0": {"https://example.com/soup"},
	}
}

func (f *proposalFixture) pending(t *testing.T) int {
	t.Helper()
	n, err := f.proposals.Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestImportProposalReview(t *testing.T) {
	f := newProposalFixture(t)
	p := f.proposeImport(t)
	w := f.do(http.MethodGet, "/proposals/"+p.ID, false)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, body)
	}
	wantAll(t, body, "<html", `action="/base/proposals/`+p.ID+`/import"`, `action="/base/proposals/`+p.ID+`/discard"`,
		`value="Soup"`, `value="5"`, `value="1 l stock"`, "Boil.", `value="https://example.com/soup"`)
	if strings.Contains(body, "Import from URL") {
		t.Error("offers Import from URL")
	}
}

func TestImportProposalSave(t *testing.T) {
	f := newProposalFixture(t)
	p := f.proposeImport(t)

	w := post(f.router, "/proposals/"+p.ID+"/import", importForm())
	id, ok := strings.CutPrefix(w.Header().Get("Location"), "/base/meals/")
	if w.Code != http.StatusSeeOther || !ok {
		t.Fatalf("status %d, location %q: %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	m := f.load(t, id)
	if m.Name != "Better soup" || m.Servings == nil || *m.Servings != 8 || len(m.Instructions) != 2 ||
		!slices.Equal(m.Ingredients, models.StringList{"2 l stock"}) ||
		len(m.Sources) != 1 || m.Sources[0].URL != "https://example.com/soup" {
		t.Errorf("saved %+v", m)
	}
	if f.pending(t) != 0 {
		t.Error("proposal still pending")
	}

	w = post(f.router, "/proposals/"+p.ID+"/import", importForm())
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/base/proposals" {
		t.Errorf("second post: status %d, location %q", w.Code, w.Header().Get("Location"))
	}
	if n := f.mealCount(t); n != 1 {
		t.Errorf("%d meals", n)
	}
}

func TestImportProposalSimultaneousPosts(t *testing.T) {
	f := newProposalFixture(t)
	p := f.proposeImport(t)

	responses := make([]*httptest.ResponseRecorder, 6)
	var wg sync.WaitGroup
	for i := range responses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			responses[i] = post(f.router, "/proposals/"+p.ID+"/import", importForm())
		}()
	}
	wg.Wait()

	for _, w := range responses {
		if w.Code != http.StatusSeeOther {
			t.Errorf("status %d: %s", w.Code, w.Body)
		}
	}
	if n := f.mealCount(t); n != 1 {
		t.Errorf("%d meals", n)
	}
}

func TestImportProposalRejected(t *testing.T) {
	f := newProposalFixture(t)
	existing := f.fullMeal(t) // has source https://example.com/curry
	p := f.proposeImport(t)

	noName, badServings, duplicate := importForm(), importForm(), importForm()
	noName.Set("name", "")
	badServings.Set("servings", "0")
	duplicate.Set("source_url_0", "https://example.com/curry")

	for name, tc := range map[string]struct {
		form url.Values
		want []string
	}{
		"no name":   {noName, []string{"Name is required", `value="2 l stock"`}},
		"servings":  {badServings, []string{"Must be a positive number", `value="Better soup"`}},
		"duplicate": {duplicate, []string{"already been imported", "/base/meals/" + existing.ID, `value="Better soup"`, `value="8"`}},
	} {
		w := post(f.router, "/proposals/"+p.ID+"/import", tc.form)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status %d", name, w.Code)
		}
		wantAll(t, w.Body.String(), append(tc.want, `action="/base/proposals/`+p.ID+`/import"`,
			`action="/base/proposals/`+p.ID+`/discard"`)...)
	}
	if f.pending(t) != 1 || f.mealCount(t) != 1 {
		t.Errorf("pending %d, meals %d", f.pending(t), f.mealCount(t))
	}
}

func TestImportProposalWrongKind(t *testing.T) {
	f := newProposalFixture(t)
	m := f.fullMeal(t)
	p := f.propose(t, m, "Rename", models.EditProposalPayload{Name: ptr("x")})
	if w := post(f.router, "/proposals/"+p.ID+"/import", importForm()); w.Code != http.StatusNotFound {
		t.Errorf("status %d", w.Code)
	}
	if f.pending(t) != 1 || f.mealCount(t) != 1 {
		t.Errorf("something changed")
	}
}

func (f *proposalFixture) addShopping(t *testing.T, start, end string) *models.Proposal {
	t.Helper()
	return f.add(t, &models.Proposal{Kind: models.ProposalKindShopping},
		models.ShoppingProposalPayload{StartDate: start, EndDate: end}, day(1))
}

// unreadableShopping is a shopping proposal whose payload cannot be turned into
// a date range.
func (f *proposalFixture) unreadableShopping(t *testing.T, payload string) *models.Proposal {
	t.Helper()
	p := &models.Proposal{Kind: models.ProposalKindShopping, Payload: payload}
	if err := f.proposals.Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestShoppingProposalList(t *testing.T) {
	f := newProposalFixture(t)
	p := f.addShopping(t, "2026-12-29", "2027-01-04")

	w := f.do(http.MethodGet, "/proposals", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	wantAll(t, w.Body.String(), `href="/base/proposals/`+p.ID+`"`, "Shopping", "29 Dec – 4 Jan")
	for _, wrong := range []string{"Deleted recipe", ">Edit<"} {
		if strings.Contains(w.Body.String(), wrong) {
			t.Errorf("shopping proposal shown with %q: %s", wrong, w.Body)
		}
	}
}

func TestShoppingProposalReviewAndDiscard(t *testing.T) {
	f := newProposalFixture(t)
	p := f.addShopping(t, "2026-12-29", "2027-01-04")
	discard := "/base/proposals/" + p.ID + "/discard"

	for _, htmx := range []bool{true, false} {
		w := f.do(http.MethodGet, "/proposals/"+p.ID, htmx)
		if w.Code != http.StatusOK {
			t.Fatalf("htmx=%v: status %d: %s", htmx, w.Code, w.Body)
		}
		body := w.Body.String()
		wantAll(t, body, "Shopping", "29 Dec – 4 Jan", `action="`+discard+`"`)
		if strings.Contains(body, "Recipe deleted") {
			t.Errorf("shown as a deleted recipe: %s", body)
		}
		if strings.Contains(body, "<html") == htmx {
			t.Errorf("htmx=%v: wrong page wrapping", htmx)
		}
	}

	w := f.do(http.MethodPost, "/proposals/"+p.ID+"/discard", false)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/base/proposals" {
		t.Errorf("discard: status %d, location %q", w.Code, w.Header().Get("Location"))
	}
	if n := f.pending(t); n != 0 {
		t.Errorf("pending = %d after discard", n)
	}
}

func TestShoppingProposalUnreadable(t *testing.T) {
	for name, payload := range map[string]string{
		"not JSON":  `<script>`,
		"no dates":  `{}`,
		"bad start": `{"start_date":"<script>","end_date":"2027-01-04"}`,
		"bad end":   `{"start_date":"2026-12-29","end_date":"soon"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newProposalFixture(t)
			p := f.unreadableShopping(t, payload)
			for _, target := range []string{"/proposals", "/proposals/" + p.ID} {
				w := f.do(http.MethodGet, target, true)
				if w.Code != http.StatusOK {
					t.Fatalf("%s: status %d: %s", target, w.Code, w.Body)
				}
				wantAll(t, w.Body.String(), "Unreadable shopping list")
				if strings.Contains(w.Body.String(), "<script>") {
					t.Errorf("%s: unescaped payload: %s", target, w.Body)
				}
			}
			w := f.do(http.MethodGet, "/proposals/"+p.ID, true)
			wantAll(t, w.Body.String(), `action="/base/proposals/`+p.ID+`/discard"`)
		})
	}
}
