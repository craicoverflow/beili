package shopping

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

// ForRange combines the ingredients of everything planned from start to end,
// with both days included.
func ForRange(ctx context.Context, plans *store.PlanStore, meals *store.MealStore, start, end time.Time) (List, error) {
	entries, err := plans.GetRange(ctx, start, end.AddDate(0, 0, 1))
	if err != nil {
		return List{}, fmt.Errorf("load plan: %w", err)
	}

	// GetRange's meals carry no ingredients or servings, so load each recipe.
	recipes := map[string]*models.Meal{}
	for i := range entries {
		e := &entries[i]
		if e.Meal == nil || e.IsLeftover {
			continue
		}
		id := e.Meal.ID
		recipe, loaded := recipes[id]
		if !loaded {
			recipe, err = meals.GetByID(ctx, id, "")
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return List{}, fmt.Errorf("load meal %s: %w", id, err)
			}
			recipes[id] = recipe // nil if the recipe is gone
		}
		e.Meal = recipe
	}
	return Combine(entries), nil
}
