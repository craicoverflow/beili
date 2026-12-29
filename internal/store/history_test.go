package store_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

var historyToday = time.Date(2026, time.June, 15, 0, 0, 0, 0, time.UTC)

type historyFixture struct {
	t     *testing.T
	db    *sql.DB
	meals *store.MealStore
	plans *store.PlanStore
}

func newHistoryFixture(t *testing.T) historyFixture {
	t.Helper()
	db := openTestDB(t)
	return historyFixture{t: t, db: db, meals: store.NewMealStore(db), plans: store.NewPlanStore(db)}
}

func (f historyFixture) meal(m models.Meal) *models.Meal {
	f.t.Helper()
	if err := f.meals.Create(context.Background(), &m, nil); err != nil {
		f.t.Fatalf("Create %q: %v", m.Name, err)
	}
	return &m
}

func (f historyFixture) plan(mealID, date string, leftover bool) {
	f.t.Helper()
	// SetEntry keeps one entry per date and meal type, so give each meal its own.
	entry := &models.MealPlanEntry{Date: date, MealType: models.MealType(mealID), MealID: &mealID, IsLeftover: leftover}
	if err := f.plans.SetEntry(context.Background(), entry); err != nil {
		f.t.Fatalf("SetEntry: %v", err)
	}
}

func (f historyFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
}

func (f historyFixture) cooked(mealID, date string) {
	f.t.Helper()
	f.exec(`INSERT INTO cooked_log (id, meal_id, cooked_on, created_at) VALUES (?, ?, ?, ?)`,
		mealID+date, mealID, date, time.Now().UTC())
}

func (f historyFixture) history(filters store.HistoryFilters) ([]store.MealHistory, bool) {
	f.t.Helper()
	got, hasMore, err := f.meals.History(context.Background(), historyToday, filters)
	if err != nil {
		f.t.Fatalf("History: %v", err)
	}
	return got, hasMore
}

func historyNames(h []store.MealHistory) []string {
	names := []string{}
	for _, m := range h {
		names = append(names, m.Name)
	}
	return names
}

func str(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func TestMealHistory_Dates(t *testing.T) {
	f := newHistoryFixture(t)
	curry := f.meal(models.Meal{Name: "Curry"})
	f.plan(curry.ID, "2026-06-08", false)
	f.plan(curry.ID, "2026-06-09", true)  // leftovers
	f.plan(curry.ID, "2026-06-15", true)  // leftovers today
	f.plan(curry.ID, "2026-06-20", false) // later
	f.plan(curry.ID, "2026-06-18", false) // next

	got, _ := f.history(store.HistoryFilters{Limit: 20})
	h := got[0]
	if h.TimesPlanned != 1 || str(h.LastPlanned) != "2026-06-08" || str(h.LastHad) != "2026-06-08" ||
		h.TimesCooked != 0 || h.LastCooked != nil || str(h.NextPlanned) != "2026-06-18" {
		t.Errorf("planned, never cooked: got planned %d %s, had %s, cooked %d %s, next %s",
			h.TimesPlanned, str(h.LastPlanned), str(h.LastHad), h.TimesCooked, str(h.LastCooked), str(h.NextPlanned))
	}
	if h.AverageRating != nil || h.RatingCount != 0 {
		t.Errorf("unrated: got %v from %d", h.AverageRating, h.RatingCount)
	}
}

func TestMealHistory_TodayIsNotHad(t *testing.T) {
	f := newHistoryFixture(t)
	soup := f.meal(models.Meal{Name: "Soup"})
	f.plan(soup.ID, "2026-06-15", false)

	got, _ := f.history(store.HistoryFilters{Limit: 20})
	h := got[0]
	if h.TimesPlanned != 0 || h.LastPlanned != nil || h.LastHad != nil || str(h.NextPlanned) != "2026-06-15" {
		t.Errorf("got planned %d %s, had %s, next %s",
			h.TimesPlanned, str(h.LastPlanned), str(h.LastHad), str(h.NextPlanned))
	}
}

func TestMealHistory_Family(t *testing.T) {
	f := newHistoryFixture(t)
	original := f.meal(models.Meal{Name: "Stew", MealTypes: models.MealTypes{models.MealTypeLunch}})
	older := f.meal(models.Meal{Name: "Stew, mild", ParentMealID: &original.ID})
	newer := f.meal(models.Meal{
		Name: "Stew, hot", ParentMealID: &original.ID, Category: models.CategoryToddler,
		MealTypes: models.MealTypes{models.MealTypeDinner},
	})
	f.plan(original.ID, "2026-06-08", false)
	f.cooked(original.ID, "2026-06-10")
	f.cooked(older.ID, "2026-06-01")
	for _, r := range []struct {
		meal, user string
		rating     int
	}{{original.ID, "a", 5}, {original.ID, "b", 4}, {older.ID, "a", 3}} {
		f.exec(`INSERT INTO meal_ratings (meal_id, user_id, rating, updated_at) VALUES (?, ?, ?, ?)`,
			r.meal, r.user, r.rating, time.Now().UTC())
	}

	got, hasMore := f.history(store.HistoryFilters{Limit: 20})
	if len(got) != 1 || hasMore {
		t.Fatalf("got %v, has_more %v, want one family", historyNames(got), hasMore)
	}
	h := got[0]
	if h.ID != newer.ID || h.Name != "Stew, hot" || h.Category != models.CategoryToddler ||
		!slices.Equal(h.MealTypes, newer.MealTypes) {
		t.Errorf("got %+v, want the newest revision", h)
	}
	if h.TimesPlanned != 1 || str(h.LastPlanned) != "2026-06-08" || h.TimesCooked != 2 ||
		str(h.LastCooked) != "2026-06-10" || str(h.LastHad) != "2026-06-10" {
		t.Errorf("got planned %d %s, cooked %d %s, had %s",
			h.TimesPlanned, str(h.LastPlanned), h.TimesCooked, str(h.LastCooked), str(h.LastHad))
	}
	if h.RatingCount != 3 || h.AverageRating == nil || *h.AverageRating != 4 {
		t.Errorf("rating: got %v from %d, want 4 from 3", h.AverageRating, h.RatingCount)
	}

	// Only the newest revision is filtered on.
	for _, filters := range []store.HistoryFilters{{MealType: "lunch", Limit: 20}, {Category: "main", Limit: 20}} {
		if got, _ := f.history(filters); len(got) != 0 {
			t.Errorf("%+v: got %v, want nothing", filters, historyNames(got))
		}
	}
}

func TestMealHistory_NewestLeafAndDeletedParent(t *testing.T) {
	f := newHistoryFixture(t)
	root := f.meal(models.Meal{Name: "Root"})
	branch := f.meal(models.Meal{Name: "Branch", ParentMealID: &root.ID})
	f.meal(models.Meal{Name: "Leaf", ParentMealID: &root.ID})
	// The newest of all has a newer version of its own, so it is not the result.
	f.exec(`UPDATE meals SET created_at = ? WHERE id = ?`, time.Now().UTC().Add(time.Hour), branch.ID)
	f.meal(models.Meal{Name: "Twig", ParentMealID: &branch.ID})
	gone := "no-such-meal"
	orphan := f.meal(models.Meal{Name: "Orphan"})
	f.exec(`PRAGMA foreign_keys = OFF`)
	f.exec(`UPDATE meals SET parent_meal_id = ? WHERE id = ?`, gone, orphan.ID)

	got, _ := f.history(store.HistoryFilters{Limit: 20})
	if names := historyNames(got); !slices.Equal(names, []string{"Orphan", "Twig"}) {
		t.Errorf("got %v, want [Orphan Twig]", names)
	}
}

func TestMealHistory_FiltersOrderAndPaging(t *testing.T) {
	f := newHistoryFixture(t)
	dinner := models.MealTypes{models.MealTypeDinner}
	recent := f.meal(models.Meal{Name: "Recent", MealTypes: dinner})
	bOld := f.meal(models.Meal{Name: "b old", MealTypes: dinner})
	aOld := f.meal(models.Meal{Name: "A old", MealTypes: dinner})
	f.meal(models.Meal{Name: "Never B", MealTypes: dinner})
	f.meal(models.Meal{Name: "Never A", Category: models.CategoryBaking})
	f.plan(recent.ID, "2026-06-10", false)
	f.plan(bOld.ID, "2026-05-01", false)
	f.cooked(aOld.ID, "2026-05-01")

	for _, tt := range []struct {
		filters store.HistoryFilters
		want    []string
		hasMore bool
	}{
		{store.HistoryFilters{Limit: 20}, []string{"A old", "b old", "Recent", "Never A", "Never B"}, false},
		{store.HistoryFilters{Category: "all", Limit: 2}, []string{"A old", "b old"}, true},
		{store.HistoryFilters{Limit: 2, Offset: 2}, []string{"Recent", "Never A"}, true},
		{store.HistoryFilters{Limit: 2, Offset: 3}, []string{"Never A", "Never B"}, false},
		{store.HistoryFilters{Limit: 2, Offset: 9}, []string{}, false},
		{store.HistoryFilters{Category: "baking", Limit: 20}, []string{"Never A"}, false},
		{store.HistoryFilters{MealType: "dinner", Limit: 20}, []string{"A old", "b old", "Recent", "Never B"}, false},
	} {
		got, hasMore := f.history(tt.filters)
		if names := historyNames(got); !slices.Equal(names, tt.want) || hasMore != tt.hasMore {
			t.Errorf("%+v: got %v, has_more %v; want %v, %v", tt.filters, names, hasMore, tt.want, tt.hasMore)
		}
	}
}
