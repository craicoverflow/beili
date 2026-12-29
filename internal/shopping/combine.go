package shopping

import (
	"slices"
	"strings"

	"github.com/craicoverflow/beili/internal/models"
)

// Item is one ingredient across every planned recipe that uses it.
type Item struct {
	Name   string
	Needed Amount   // rounded; empty if no line gave an amount
	Meals  []string // each meal once, in plan order
}

// List is the combined shopping list for a set of plan entries.
type List struct {
	Items []Item // in first-seen order
	// MealsWithoutIngredients names planned meals that the items do not cover:
	// free-text meals and recipes with no ingredients.
	MealsWithoutIngredients []string
}

// Combine adds up the ingredients of the plan entries, in the order given.
// Each entry's Meal must be the full recipe, or nil. Leftovers are ignored, and
// each recipe is scaled to the entry's servings when both are known.
func Combine(entries []models.MealPlanEntry) List {
	var list List
	index := map[string]int{} // Key of a name to its position in list.Items
	for _, e := range entries {
		if e.IsLeftover {
			continue
		}
		name := e.CustomMeal
		covered := false
		if e.Meal != nil {
			name = e.Meal.Name
			ratio := servingRatio(e)
			for _, line := range e.Meal.Ingredients {
				if strings.TrimSpace(line) == "" {
					continue
				}
				covered = true
				ingredientName, amount := ParseLine(line)
				key := Key(ingredientName)
				i, ok := index[key]
				if !ok {
					i = len(list.Items)
					index[key] = i
					list.Items = append(list.Items, Item{Name: ingredientName})
				}
				item := &list.Items[i]
				for _, q := range amount {
					q.Value *= ratio
					item.Needed = item.Needed.add(q)
				}
				item.Meals = appendNew(item.Meals, name)
			}
		}
		if !covered && name != "" {
			list.MealsWithoutIngredients = appendNew(list.MealsWithoutIngredients, name)
		}
	}
	for i := range list.Items {
		list.Items[i].Needed = list.Items[i].Needed.Rounded()
	}
	return list
}

// servingRatio is what the recipe's amounts are multiplied by for this entry.
func servingRatio(e models.MealPlanEntry) float64 {
	if e.Servings == nil || e.Meal.Servings == nil || *e.Servings <= 0 || *e.Meal.Servings <= 0 {
		return 1
	}
	return float64(*e.Servings) / float64(*e.Meal.Servings)
}

func appendNew(s []string, v string) []string {
	if slices.Contains(s, v) {
		return s
	}
	return append(s, v)
}
