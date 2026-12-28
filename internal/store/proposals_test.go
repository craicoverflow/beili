package store_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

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
