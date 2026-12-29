package shopping

import (
	"reflect"
	"testing"

	"github.com/craicoverflow/beili/internal/models"
)

func recipe(name string, servings int, lines ...string) *models.Meal {
	m := &models.Meal{Name: name, Ingredients: lines}
	if servings > 0 {
		m.Servings = &servings
	}
	return m
}

func planned(m *models.Meal) models.MealPlanEntry { return models.MealPlanEntry{Meal: m} }

func plannedFor(m *models.Meal, servings int) models.MealPlanEntry {
	return models.MealPlanEntry{Meal: m, Servings: &servings}
}

func leftovers(m *models.Meal) models.MealPlanEntry {
	return models.MealPlanEntry{Meal: m, IsLeftover: true}
}

func formatted(l List) []string {
	var out []string
	for _, it := range l.Items {
		out = append(out, Format(it.Name, it.Needed))
	}
	return out
}

func TestCombine(t *testing.T) {
	mince := recipe("Chilli", 4, "500 g mince")
	tomatoes := recipe("Sauce", 0, "400 g can tomatoes")
	tests := []struct {
		name    string
		entries []models.MealPlanEntry
		want    []string
	}{
		{
			"same ingredient across recipes, in first-seen order",
			[]models.MealPlanEntry{
				planned(recipe("A", 0, "2 onions, diced", "1 Red onion", "2 cloves garlic")),
				planned(recipe("B", 0, "3 Onions", "10 g garlic")),
			},
			[]string{"Onions (5)", "Red onion (1)", "Garlic (2 cloves + 10g)"},
		},
		{"package planned twice", []models.MealPlanEntry{planned(tomatoes), planned(tomatoes)}, []string{"Tomatoes (2 x 400g can)"}},
		{"recipe planned twice", []models.MealPlanEntry{planned(mince), planned(mince)}, []string{"Mince (1kg)"}},
		{"leftovers add nothing", []models.MealPlanEntry{planned(mince), leftovers(mince)}, []string{"Mince (500g)"}},
		{"scaled to the entry's servings", []models.MealPlanEntry{plannedFor(mince, 5), plannedFor(mince, 6)}, []string{"Mince (1.375kg)"}},
		{
			"not scaled without both servings",
			[]models.MealPlanEntry{plannedFor(recipe("A", 0, "100 g rice"), 6), plannedFor(recipe("B", 4, "100 g oats"), 0)},
			[]string{"Rice (100g)", "Oats (100g)"},
		},
		{
			"rounded once, after adding",
			[]models.MealPlanEntry{planned(recipe("A", 0, "0.4 egg", "0.4 egg"))},
			[]string{"Egg (1)"},
		},
		{
			"thirds add back up to a whole",
			[]models.MealPlanEntry{plannedFor(recipe("A", 3, "100 g rice"), 1), plannedFor(recipe("B", 3, "100 g rice"), 2)},
			[]string{"Rice (100g)"},
		},
		{
			"a line with no amount adds nothing",
			[]models.MealPlanEntry{planned(recipe("A", 0, "Salt, to taste", "Pepper", "5 g salt", "pepper, ground", ""))},
			[]string{"Salt (5g)", "Pepper"},
		},
	}
	for _, tt := range tests {
		if got := formatted(Combine(tt.entries)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestCombineReturnsRoundedAmounts(t *testing.T) {
	got := Combine([]models.MealPlanEntry{plannedFor(recipe("A", 4, "1 onion"), 5)})
	want := []Item{{Name: "Onion", Needed: Amount{{"", 2}}, Meals: []string{"A"}}}
	if !reflect.DeepEqual(got.Items, want) {
		t.Errorf("Items = %+v, want %+v", got.Items, want)
	}
}

func TestCombineNamesMeals(t *testing.T) {
	stew := recipe("Stew", 0, "1 onion", "1 onion, sliced")
	soup := recipe("Soup", 0, "1 onion")
	empty := recipe("Toast", 0)
	blank := recipe("Tea", 0, "  ")
	takeaway := models.MealPlanEntry{CustomMeal: "Takeaway"}

	got := Combine([]models.MealPlanEntry{
		planned(soup), planned(stew), takeaway, planned(empty), planned(soup),
		takeaway, planned(blank), planned(empty),
		{}, // a recipe that is gone
		leftovers(recipe("Leftover only", 0)),
		{CustomMeal: "Leftover takeaway", IsLeftover: true},
	})

	if len(got.Items) != 1 || !reflect.DeepEqual(got.Items[0].Meals, []string{"Soup", "Stew"}) {
		t.Errorf("Items = %+v, want one onion item for Soup and Stew", got.Items)
	}
	want := []string{"Takeaway", "Toast", "Tea"}
	if !reflect.DeepEqual(got.MealsWithoutIngredients, want) {
		t.Errorf("MealsWithoutIngredients = %q, want %q", got.MealsWithoutIngredients, want)
	}
}
