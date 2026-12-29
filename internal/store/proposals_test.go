package store_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

func newImportProposal(summary string) *models.Proposal {
	return &models.Proposal{
		Kind:    models.ProposalKindImport,
		Summary: summary,
		Payload: `{"name":"Zanzibar Pilau"}`,
	}
}

func TestProposal_EditRoundTrip(t *testing.T) {
	s := store.NewProposalStore(openTestDB(t))
	ctx := context.Background()

	mealID := "meal-1"
	base := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)
	empty := ""
	p := &models.Proposal{
		Kind:          models.ProposalKindEdit,
		MealID:        &mealID,
		BaseUpdatedAt: &base,
		Summary:       "clear the notes",
		// Description is omitted (leave alone); Notes is empty (blank it).
		Payload: `{"notes":"","ingredients":[],"clear":["prep_time"]}`,
	}
	if err := s.Create(ctx, p); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if p.ID == "" || p.CreatedAt.IsZero() {
		t.Fatalf("expected ID and CreatedAt to be set, got %q %v", p.ID, p.CreatedAt)
	}

	got, err := s.GetByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Kind != models.ProposalKindEdit || got.Summary != p.Summary || got.Payload != p.Payload {
		t.Errorf("got %+v, want %+v", got, p)
	}
	if got.MealID == nil || *got.MealID != mealID {
		t.Errorf("MealID = %v, want %q", got.MealID, mealID)
	}
	if got.BaseUpdatedAt == nil || !got.BaseUpdatedAt.Equal(base) {
		t.Errorf("BaseUpdatedAt = %v, want %v", got.BaseUpdatedAt, base)
	}
	if !got.CreatedAt.Equal(p.CreatedAt) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, p.CreatedAt)
	}

	payload, err := got.EditPayload()
	if err != nil {
		t.Fatalf("EditPayload: %v", err)
	}
	want := &models.EditProposalPayload{
		Notes:       &empty,
		Ingredients: &models.StringList{},
		Clear:       []string{"prep_time"},
	}
	if !reflect.DeepEqual(payload, want) {
		t.Errorf("payload = %+v, want %+v", payload, want)
	}
	if _, err := got.ImportPayload(); err == nil {
		t.Error("ImportPayload on an edit proposal should fail")
	}
}

func TestProposal_ImportRoundTrip(t *testing.T) {
	s := store.NewProposalStore(openTestDB(t))
	ctx := context.Background()

	want := &models.ImportProposalPayload{
		Name:        "Pilau",
		MealTypes:   models.MealTypes{models.MealTypeDinner},
		PrepTime:    intPtr(0),
		Ingredients: []string{"rice"},
		Sources: models.ProposalSources{
			{Type: models.SourceTypeURL, Title: "Site", URL: "https://example.com/pilau", PageReference: "p.4", Notes: "n"},
		},
	}
	p := &models.Proposal{Kind: models.ProposalKindImport}
	if err := p.SetPayload(want); err != nil {
		t.Fatalf("SetPayload: %v", err)
	}
	// Database identifiers on a source must not leak into the stored JSON.
	if containsAny(p.Payload, `"ID"`, `"MealID"`, `"CreatedAt"`) {
		t.Errorf("payload leaks source internals: %s", p.Payload)
	}
	if err := s.Create(ctx, p); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := s.GetByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.MealID != nil || got.BaseUpdatedAt != nil {
		t.Errorf("import should have no meal reference, got %v %v", got.MealID, got.BaseUpdatedAt)
	}
	payload, err := got.ImportPayload()
	if err != nil {
		t.Fatalf("ImportPayload: %v", err)
	}
	if !reflect.DeepEqual(payload, want) {
		t.Errorf("payload = %+v, want %+v", payload, want)
	}
	if _, err := got.EditPayload(); err == nil {
		t.Error("EditPayload on an import proposal should fail")
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestProposal_ListCountDelete(t *testing.T) {
	s := store.NewProposalStore(openTestDB(t))
	ctx := context.Background()

	for _, summary := range []string{"first", "second", "third"} {
		if err := s.Create(ctx, newImportProposal(summary)); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var order []string
	for _, p := range list {
		order = append(order, p.Summary)
	}
	if want := []string{"third", "second", "first"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}

	if err := s.Delete(ctx, list[0].ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n, err := s.Count(ctx); err != nil || n != 2 {
		t.Errorf("Count = %d, %v; want 2", n, err)
	}
	if _, err := s.GetByID(ctx, list[0].ID); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("GetByID after delete: %v", err)
	}
	if err := s.Delete(ctx, list[0].ID); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("second Delete: %v", err)
	}
}

func TestProposal_Cap(t *testing.T) {
	s := store.NewProposalStore(openTestDB(t))
	ctx := context.Background()

	for i := 0; i < store.MaxPendingProposals; i++ {
		if err := s.Create(ctx, newImportProposal("p")); err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
	}
	if err := s.Create(ctx, newImportProposal("one too many")); !errors.Is(err, store.ErrTooManyProposals) {
		t.Errorf("Create over cap: %v", err)
	}
	if n, err := s.Count(ctx); err != nil || n != 100 {
		t.Errorf("Count = %d, %v; want 100", n, err)
	}
}

func TestProposal_IsolatedFromMeals(t *testing.T) {
	db := openTestDB(t)
	meals := store.NewMealStore(db)
	proposals := store.NewProposalStore(db)
	ctx := context.Background()

	if err := proposals.Create(ctx, newImportProposal("pending")); err != nil {
		t.Fatalf("Create: %v", err)
	}

	for _, f := range []store.ListFilters{{Category: "all"}, {Query: "Zanzibar", Category: "all"}} {
		list, err := meals.List(ctx, f)
		if err != nil || len(list) != 0 {
			t.Errorf("List(%+v) = %d meals, %v; want none", f, len(list), err)
		}
		page, _, err := meals.Page(ctx, f)
		if err != nil || len(page) != 0 {
			t.Errorf("Page(%+v) = %d meals, %v; want none", f, len(page), err)
		}
	}
	if _, err := meals.Random(ctx, store.ListFilters{Category: "all"}); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Random: %v, want sql.ErrNoRows", err)
	}
}

func TestProposal_SurvivesMealDelete(t *testing.T) {
	db := openTestDB(t)
	meals := store.NewMealStore(db)
	proposals := store.NewProposalStore(db)
	ctx := context.Background()

	meal := &models.Meal{Name: "Stew"}
	if err := meals.Create(ctx, meal, nil); err != nil {
		t.Fatalf("Create meal: %v", err)
	}
	p := &models.Proposal{Kind: models.ProposalKindEdit, MealID: &meal.ID, BaseUpdatedAt: &meal.UpdatedAt, Payload: `{}`}
	if err := proposals.Create(ctx, p); err != nil {
		t.Fatalf("Create proposal: %v", err)
	}
	if err := meals.Delete(ctx, meal.ID); err != nil {
		t.Fatalf("Delete meal: %v", err)
	}
	got, err := proposals.GetByID(ctx, p.ID)
	if err != nil || got.MealID == nil || *got.MealID != meal.ID {
		t.Errorf("proposal after meal delete = %+v, %v", got, err)
	}
}

// approvalFixture is a meal carrying every kind of attached record that an
// in-place update must keep.
type approvalFixture struct {
	db        *sql.DB
	meals     *store.MealStore
	proposals *store.ProposalStore
	meal      *models.Meal
}

func newApprovalFixture(t *testing.T) approvalFixture {
	t.Helper()
	db := openTestDB(t)
	f := approvalFixture{db: db, meals: store.NewMealStore(db), proposals: store.NewProposalStore(db)}
	ctx := context.Background()
	m := &models.Meal{
		Name:          "Curry",
		Description:   "mild",
		MealTypes:     models.MealTypes{models.MealTypeDinner},
		Cuisine:       "Indian",
		PrepTime:      intPtr(10),
		CookTime:      intPtr(30),
		Servings:      intPtr(2),
		Ingredients:   models.StringList{"1 onion"},
		ShoppingNames: models.StringList{"Onion"},
		Instructions:  models.StringList{"Chop"},
		ImageURL:      "https://example.com/c.jpg",
		Notes:         "good",
	}
	src := []models.Source{{Type: models.SourceTypeURL, Title: "Site", URL: "https://example.com/c"}}
	if err := f.meals.Create(ctx, m, src); err != nil {
		t.Fatalf("Create meal: %v", err)
	}
	if err := f.meals.UpsertUserRating(ctx, m.ID, "u1", 4); err != nil {
		t.Fatal(err)
	}
	if err := f.meals.LogCooked(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.meals.AddFeedback(ctx, m.ID, "needs heat"); err != nil {
		t.Fatal(err)
	}
	entry := &models.MealPlanEntry{Date: "2026-03-04", MealType: models.MealTypeDinner, MealID: &m.ID}
	if err := store.NewPlanStore(db).SetEntry(ctx, entry); err != nil {
		t.Fatal(err)
	}
	f.meal = f.get(t, m.ID)
	return f
}

func (f approvalFixture) get(t *testing.T, id string) *models.Meal {
	t.Helper()
	m, err := f.meals.GetByID(context.Background(), id, "u1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	return m
}

func (f approvalFixture) proposeEdit(t *testing.T, payload models.EditProposalPayload) string {
	t.Helper()
	p := &models.Proposal{Kind: models.ProposalKindEdit, MealID: &f.meal.ID, BaseUpdatedAt: &f.meal.UpdatedAt}
	if err := p.SetPayload(payload); err != nil {
		t.Fatal(err)
	}
	if err := f.proposals.Create(context.Background(), p); err != nil {
		t.Fatalf("Create proposal: %v", err)
	}
	return p.ID
}

func (f approvalFixture) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f approvalFixture) exec(t *testing.T, query string) {
	t.Helper()
	if _, err := f.db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func strPtr(s string) *string { return &s }

func TestProposalApprove_UpdateInPlace(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	id := f.proposeEdit(t, models.EditProposalPayload{
		Name:        strPtr("Hot curry"),
		Notes:       strPtr(""),
		Ingredients: &models.StringList{"2 onions", "chilli"},
		Clear:       []string{"prep_time"},
	})

	returned, err := f.proposals.ApproveEditUpdate(ctx, id, f.meal.UpdatedAt)
	if err != nil {
		t.Fatalf("ApproveEditUpdate: %v", err)
	}
	got := f.get(t, f.meal.ID)
	want := *f.meal
	want.Name, want.Notes, want.PrepTime = "Hot curry", "", nil
	want.Ingredients = models.StringList{"2 onions", "chilli"}
	want.ShoppingNames = nil
	want.UpdatedAt = got.UpdatedAt
	if !reflect.DeepEqual(got, &want) {
		t.Errorf("got  %+v\nwant %+v", got, &want)
	}
	if !got.UpdatedAt.After(f.meal.UpdatedAt) || !returned.UpdatedAt.Equal(got.UpdatedAt) || returned.Name != "Hot curry" {
		t.Errorf("returned %+v, stored updated_at %v", returned, got.UpdatedAt)
	}
	if fb, err := f.meals.ListFeedback(ctx, f.meal.ID); err != nil || len(fb) != 1 {
		t.Errorf("feedback = %v, %v", fb, err)
	}
	if n := f.count(t, "meal_plan WHERE meal_id IS NOT NULL"); n != 1 {
		t.Errorf("plan entries = %d", n)
	}
	if n := f.count(t, "proposals"); n != 0 {
		t.Errorf("proposals = %d", n)
	}

	if _, err := f.proposals.ApproveEditUpdate(ctx, id, got.UpdatedAt); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("second approval: %v", err)
	}
	if again := f.get(t, f.meal.ID); !reflect.DeepEqual(again, got) {
		t.Errorf("second approval changed the meal: %+v", again)
	}
}

func TestProposalApprove_KeepsShoppingNames(t *testing.T) {
	f := newApprovalFixture(t)
	// The same ingredient list resubmitted is not a change.
	id := f.proposeEdit(t, models.EditProposalPayload{
		Description: strPtr("hotter"),
		Ingredients: &models.StringList{"1 onion"},
	})
	if _, err := f.proposals.ApproveEditUpdate(context.Background(), id, f.meal.UpdatedAt); err != nil {
		t.Fatalf("ApproveEditUpdate: %v", err)
	}
	if got := f.get(t, f.meal.ID); !reflect.DeepEqual(got.ShoppingNames, f.meal.ShoppingNames) {
		t.Errorf("ShoppingNames = %v", got.ShoppingNames)
	}
}

func TestProposalApprove_Fork(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	id := f.proposeEdit(t, models.EditProposalPayload{Name: strPtr("Curry v2"), Ingredients: &models.StringList{"chilli"}})

	fork, err := f.proposals.ApproveEditFork(ctx, id, f.meal.UpdatedAt)
	if err != nil {
		t.Fatalf("ApproveEditFork: %v", err)
	}
	got := f.get(t, fork.ID)
	if fork.ID == f.meal.ID || got.ParentMealID == nil || *got.ParentMealID != f.meal.ID {
		t.Fatalf("fork not linked: %+v", got)
	}
	if got.Name != "Curry v2" || got.Cuisine != "Indian" || got.ImageURL != f.meal.ImageURL || got.ShoppingNames != nil || got.RatingCount != 0 {
		t.Errorf("fork = %+v", got)
	}
	if len(got.Sources) != 1 || got.Sources[0].URL != f.meal.Sources[0].URL || got.Sources[0].ID == f.meal.Sources[0].ID {
		t.Errorf("sources = %+v", got.Sources)
	}
	parent := f.get(t, f.meal.ID)
	want := *f.meal
	want.ForkCount = 1
	if !reflect.DeepEqual(parent, &want) {
		t.Errorf("parent changed:\ngot  %+v\nwant %+v", parent, &want)
	}

	if _, err := f.proposals.ApproveEditFork(ctx, id, f.meal.UpdatedAt); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("second approval: %v", err)
	}
	if n := f.count(t, "meals"); n != 2 {
		t.Errorf("meals = %d, want 2", n)
	}
}

func newImport(t *testing.T, s *store.ProposalStore) (string, *models.Meal, []models.Source) {
	t.Helper()
	p := newImportProposal("import")
	if err := s.Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return p.ID, &models.Meal{Name: "Pilau", Ingredients: models.StringList{"rice"}},
		[]models.Source{{Type: models.SourceTypeBook, Title: "Book"}}
}

func TestProposalApprove_Import(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	id, meal, sources := newImport(t, f.proposals)

	// An import cannot be approved as an edit.
	if _, err := f.proposals.ApproveEditUpdate(ctx, id, time.Now()); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("edit approval of an import: %v", err)
	}
	if err := f.proposals.ApproveImport(ctx, id, meal, sources); err != nil {
		t.Fatalf("ApproveImport: %v", err)
	}
	got := f.get(t, meal.ID)
	if got.Name != "Pilau" || got.Category != models.CategoryMain || len(got.Sources) != 1 || got.Sources[0].Title != "Book" {
		t.Errorf("got %+v", got)
	}

	again := &models.Meal{Name: "Pilau"}
	if err := f.proposals.ApproveImport(ctx, id, again, nil); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("second approval: %v", err)
	}
	if meals, pending := f.count(t, "meals"), f.count(t, "proposals"); meals != 2 || pending != 0 {
		t.Errorf("meals = %d, proposals = %d", meals, pending)
	}
}

func TestProposalApprove_StaleAndMissing(t *testing.T) {
	ctx := context.Background()
	approvals := map[string]func(*store.ProposalStore, string, time.Time) error{
		"update": func(s *store.ProposalStore, id string, at time.Time) error {
			_, err := s.ApproveEditUpdate(ctx, id, at)
			return err
		},
		"fork": func(s *store.ProposalStore, id string, at time.Time) error {
			_, err := s.ApproveEditFork(ctx, id, at)
			return err
		},
	}
	for name, approve := range approvals {
		t.Run(name, func(t *testing.T) {
			f := newApprovalFixture(t)
			id := f.proposeEdit(t, models.EditProposalPayload{Name: strPtr("x")})

			err := approve(f.proposals, id, f.meal.UpdatedAt.Add(-time.Nanosecond))
			if !errors.Is(err, store.ErrStaleProposal) {
				t.Errorf("stale: %v", err)
			}
			if got := f.get(t, f.meal.ID); !reflect.DeepEqual(got, f.meal) || f.count(t, "meals") != 1 {
				t.Errorf("stale approval changed meals: %+v", got)
			}
			if _, err := f.proposals.GetByID(ctx, id); err != nil {
				t.Errorf("proposal after stale: %v", err)
			}

			if err := f.meals.Delete(ctx, f.meal.ID); err != nil {
				t.Fatal(err)
			}
			if err := approve(f.proposals, id, f.meal.UpdatedAt); !errors.Is(err, store.ErrMealNotFound) {
				t.Errorf("missing meal: %v", err)
			}
			if _, err := f.proposals.GetByID(ctx, id); err != nil {
				t.Errorf("proposal after missing meal: %v", err)
			}
		})
	}
}

// A write that fails part way must leave no half-made meal and keep the
// proposal for another try.
func TestProposalApprove_Rollback(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	edit := f.proposeEdit(t, models.EditProposalPayload{Name: strPtr("x")})
	imp, meal, sources := newImport(t, f.proposals)
	// Sources are inserted after the meal row, so this fails mid-transaction.
	f.exec(t, `CREATE TRIGGER fail_source BEFORE INSERT ON sources BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	f.exec(t, `CREATE TRIGGER fail_update BEFORE UPDATE ON meals BEGIN SELECT RAISE(ABORT, 'boom'); END`)

	if _, err := f.proposals.ApproveEditUpdate(ctx, edit, f.meal.UpdatedAt); err == nil {
		t.Error("update: want error")
	}
	if _, err := f.proposals.ApproveEditFork(ctx, edit, f.meal.UpdatedAt); err == nil {
		t.Error("fork: want error")
	}
	if err := f.proposals.ApproveImport(ctx, imp, meal, sources); err == nil {
		t.Error("import: want error")
	}
	if err := f.meals.CreateFork(ctx, f.meal.ID, &models.Meal{Name: "y"}, sources); err == nil {
		t.Error("CreateFork: want error")
	}
	if meals, pending := f.count(t, "meals"), f.count(t, "proposals"); meals != 1 || pending != 2 {
		t.Errorf("meals = %d, proposals = %d; want 1 and 2", meals, pending)
	}
}

func TestProposalApprove_Concurrent(t *testing.T) {
	f := newApprovalFixture(t)
	for round := 0; round < 20; round++ {
		id, _, _ := newImport(t, f.proposals)
		errs := make(chan error, 4)
		for i := 0; i < cap(errs); i++ {
			go func() {
				errs <- f.proposals.ApproveImport(context.Background(), id, &models.Meal{Name: "Pilau"}, nil)
			}()
		}
		approved := 0
		for i := 0; i < cap(errs); i++ {
			switch err := <-errs; {
			case err == nil:
				approved++
			case !errors.Is(err, store.ErrProposalNotFound):
				t.Errorf("round %d: %v", round, err)
			}
		}
		if approved != 1 {
			t.Fatalf("round %d: approved %d times", round, approved)
		}
	}
}

func TestProposal_ShoppingRoundTrip(t *testing.T) {
	s := store.NewProposalStore(openTestDB(t))
	ctx := context.Background()

	want := &models.ShoppingProposalPayload{
		StartDate: "2026-12-29",
		EndDate:   "2027-01-04",
		Exclude:   []string{"salt"},
		Items: []models.ShoppingProposalItem{
			{Name: "Beef", Needed: "1.5kg"},
			{Name: "Eggs"},
		},
	}
	p := &models.Proposal{Kind: models.ProposalKindShopping}
	if err := p.SetPayload(want); err != nil {
		t.Fatalf("SetPayload: %v", err)
	}
	for _, key := range []string{`"start_date"`, `"end_date"`, `"exclude"`, `"items"`, `"name"`, `"needed"`} {
		if !strings.Contains(p.Payload, key) {
			t.Errorf("payload lacks %s: %s", key, p.Payload)
		}
	}
	if err := s.Create(ctx, p); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := s.GetByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Kind != models.ProposalKindShopping || got.MealID != nil || got.BaseUpdatedAt != nil {
		t.Errorf("got %+v", got)
	}
	payload, err := got.ShoppingPayload()
	if err != nil {
		t.Fatalf("ShoppingPayload: %v", err)
	}
	if !reflect.DeepEqual(payload, want) {
		t.Errorf("payload = %+v, want %+v", payload, want)
	}
	if _, err := got.ImportPayload(); err == nil {
		t.Error("ImportPayload on a shopping proposal should fail")
	}

	if err := s.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.GetByID(ctx, p.ID); !errors.Is(err, store.ErrProposalNotFound) {
		t.Errorf("GetByID after delete: %v", err)
	}
}

func TestProposal_UnknownKindRejected(t *testing.T) {
	s := store.NewProposalStore(openTestDB(t))
	ctx := context.Background()

	err := s.Create(ctx, &models.Proposal{Kind: "delete", Payload: `{}`})
	if err == nil || !strings.Contains(err.Error(), "CHECK constraint") {
		t.Errorf("Create with an unknown kind: %v, want a CHECK constraint error", err)
	}
}

// storedProposals returns every column of every proposal as SQLite holds it,
// type and all, in rowid order.
func storedProposals(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT concat_ws('|', quote(id), quote(kind), quote(meal_id), quote(base_updated_at),
		quote(summary), quote(payload), quote(created_at)) FROM proposals ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func proposalIDs(t *testing.T, s *store.ProposalStore) []string {
	t.Helper()
	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := make([]string, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	return ids
}

func TestShoppingProposalsMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := appdb.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Put the database back as it was before the upgrade.
	before011, err := os.ReadFile("../db/migrations/011_proposals.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP TABLE proposals`,
		string(before011),
		`DELETE FROM schema_migrations WHERE name = '012_shopping_proposals.sql'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	meals, proposals := store.NewMealStore(db), store.NewProposalStore(db)
	meal := &models.Meal{Name: "Stew"}
	if err := meals.Create(ctx, meal, nil); err != nil {
		t.Fatalf("Create meal: %v", err)
	}
	edit := &models.Proposal{
		Kind: models.ProposalKindEdit, MealID: &meal.ID, BaseUpdatedAt: &meal.UpdatedAt,
		Summary: "rename", Payload: `{"name":"Beef stew"}`,
	}
	imp := newImportProposal("new one")
	for _, p := range []*models.Proposal{edit, imp} {
		if err := proposals.Create(ctx, p); err != nil {
			t.Fatalf("Create %s proposal: %v", p.Kind, err)
		}
	}
	// A tie, so only the rowid order decides which the Pending list shows first.
	if _, err := db.Exec(`UPDATE proposals SET created_at = ?`, edit.CreatedAt); err != nil {
		t.Fatal(err)
	}
	stored, listed := storedProposals(t, db), proposalIDs(t, proposals)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = appdb.Open(dir)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	proposals = store.NewProposalStore(db)

	if got := storedProposals(t, db); !reflect.DeepEqual(got, stored) {
		t.Errorf("stored rows changed:\ngot  %q\nwant %q", got, stored)
	}
	if got := proposalIDs(t, proposals); !reflect.DeepEqual(got, listed) {
		t.Errorf("list order = %v, want %v", got, listed)
	}
	var indexed int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name = 'idx_proposals_created_at' AND tbl_name = 'proposals'`).Scan(&indexed); err != nil {
		t.Fatal(err)
	}
	if indexed != 1 {
		t.Error("idx_proposals_created_at was not recreated")
	}
	if err := proposals.Create(ctx, &models.Proposal{Kind: models.ProposalKindShopping, Payload: `{}`}); err != nil {
		t.Errorf("Create shopping proposal after the upgrade: %v", err)
	}

	updated, err := proposals.ApproveEditUpdate(ctx, edit.ID, meal.UpdatedAt)
	if err != nil {
		t.Fatalf("ApproveEditUpdate: %v", err)
	}
	if updated.Name != "Beef stew" {
		t.Errorf("updated name = %q", updated.Name)
	}
	if err := proposals.ApproveImport(ctx, imp.ID, &models.Meal{Name: "Pilau"}, nil); err != nil {
		t.Errorf("ApproveImport: %v", err)
	}
}
