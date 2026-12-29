package shopping

import (
	"context"
	"reflect"
	"testing"
	"time"

	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

func TestForRange(t *testing.T) {
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	meals := store.NewMealStore(db)
	plans := store.NewPlanStore(db)

	create := func(name string, lines ...string) *string {
		t.Helper()
		m := recipe(name, 4, lines...)
		m.MealTypes = models.MealTypes{models.MealTypeDinner}
		if err := meals.Create(ctx, m, nil); err != nil {
			t.Fatalf("create meal: %v", err)
		}
		return &m.ID
	}
	plan := func(date string, mealID *string, custom string, servings int) {
		t.Helper()
		e := &models.MealPlanEntry{Date: date, MealType: models.MealTypeDinner, MealID: mealID, CustomMeal: custom}
		if servings > 0 {
			e.Servings = &servings
		}
		if err := plans.SetEntry(ctx, e); err != nil {
			t.Fatalf("set entry: %v", err)
		}
	}

	chilli := create("Chilli", "500 g mince")
	gone := create("Gone", "1 leek")
	plan("2025-04-13", chilli, "", 0) // before the range
	plan("2025-04-14", chilli, "", 5)
	plan("2025-04-15", nil, "Takeaway", 0)
	plan("2025-04-16", gone, "", 0)
	plan("2025-04-17", create("Toast"), "", 0)
	plan("2025-04-20", chilli, "", 6) // the last day
	plan("2025-04-21", chilli, "", 0) // after the range
	if err := meals.Delete(ctx, *gone); err != nil {
		t.Fatalf("delete meal: %v", err)
	}

	day := func(d int) time.Time { return time.Date(2025, 4, d, 0, 0, 0, 0, time.UTC) }
	got, err := ForRange(ctx, plans, meals, day(14), day(20))
	if err != nil {
		t.Fatalf("ForRange: %v", err)
	}
	want := List{
		Items:                   []Item{{Name: "Mince", Needed: Amount{{"g", 1375}}, Meals: []string{"Chilli"}}},
		MealsWithoutIngredients: []string{"Takeaway", "Toast"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ForRange = %+v, want %+v", got, want)
	}
}

// A recipe can be deleted between reading the plan and loading the recipe. With
// foreign keys off the entry keeps pointing at it, which looks the same.
func TestForRangeSkipsRecipeThatCannotBeLoaded(t *testing.T) {
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatalf("disable foreign keys: %v", err)
	}
	plans := store.NewPlanStore(db)
	missing := "no-such-meal"
	if err := plans.SetEntry(ctx, &models.MealPlanEntry{Date: "2025-04-14", MealType: models.MealTypeDinner, MealID: &missing}); err != nil {
		t.Fatalf("set entry: %v", err)
	}

	day := time.Date(2025, 4, 14, 0, 0, 0, 0, time.UTC)
	got, err := ForRange(ctx, plans, store.NewMealStore(db), day, day)
	if err != nil {
		t.Fatalf("ForRange: %v", err)
	}
	if !reflect.DeepEqual(got, List{}) {
		t.Errorf("ForRange = %+v, want empty", got)
	}
}
