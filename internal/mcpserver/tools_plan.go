package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

const (
	// maxPlanDays is a quarter, counting both ends.
	maxPlanDays = 92
	// defaultRangeDays is how many days a range covers when it has no end.
	defaultRangeDays = 7
)

var errPlanInternal = errors.New("could not read the meal plan because of an internal error")

type getMealPlanInput struct {
	StartDate string `json:"start_date,omitempty" jsonschema:"first day, YYYY-MM-DD; default today"`
	EndDate   string `json:"end_date,omitempty" jsonschema:"last day, included, YYYY-MM-DD; default six days after start_date; at most 92 days in all"`
}

type getMealPlanOutput struct {
	Days []planDayOutput `json:"days" jsonschema:"every date in the range, including those with nothing planned"`
}

type planDayOutput struct {
	Date        string      `json:"date" jsonschema:"YYYY-MM-DD"`
	Weekday     string      `json:"weekday"`
	DinnerEmpty bool        `json:"dinner_empty" jsonschema:"true when no dinner is planned; a leftover dinner counts as planned"`
	Entries     []planEntry `json:"entries"`
}

type planEntry struct {
	MealType models.MealType `json:"meal_type"`
	RecipeID *string         `json:"recipe_id" jsonschema:"id for get_recipe; null for a free-text meal"`
	Name     string          `json:"name"`
	Servings *int            `json:"servings" jsonschema:"servings planned for this entry; null when it uses the recipe's"`
	Leftover bool            `json:"leftover" jsonschema:"true when eating leftovers, which needs no new shopping"`
	Notes    string          `json:"notes"`
}

func addPlanTools(server *mcp.Server, planStore *store.PlanStore) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_meal_plan",
		Description: "Get the meals planned in Béilí for each day in a date range, by default the seven days from today.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getMealPlanInput) (*mcp.CallToolResult, getMealPlanOutput, error) {
		out, err := getMealPlan(ctx, planStore, in)
		return nil, out, err
	})
}

func getMealPlan(ctx context.Context, planStore *store.PlanStore, in getMealPlanInput) (getMealPlanOutput, error) {
	start, end, err := parseRange(in.StartDate, in.EndDate, maxPlanDays)
	if err != nil {
		return getMealPlanOutput{}, err
	}
	// GetRange excludes its end.
	entries, err := planStore.GetRange(ctx, start, end.AddDate(0, 0, 1))
	if err != nil {
		slog.Error("mcp get_meal_plan", "err", err)
		return getMealPlanOutput{}, errPlanInternal
	}
	slices.SortStableFunc(entries, func(a, b models.MealPlanEntry) int {
		return cmp.Compare(slices.Index(models.AllMealTypes, a.MealType), slices.Index(models.AllMealTypes, b.MealType))
	})

	byDate := map[string][]models.MealPlanEntry{}
	for _, e := range entries {
		byDate[e.Date] = append(byDate[e.Date], e)
	}

	out := getMealPlanOutput{Days: []planDayOutput{}}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		day := planDayOutput{
			Date:        d.Format(time.DateOnly),
			Weekday:     d.Weekday().String(),
			DinnerEmpty: true,
			Entries:     []planEntry{},
		}
		for _, e := range byDate[day.Date] {
			entry := planEntry{MealType: e.MealType, Name: e.CustomMeal, Servings: e.Servings, Leftover: e.IsLeftover, Notes: e.Notes}
			// MealID may still name a deleted recipe, so go by the joined Meal.
			if e.Meal != nil {
				entry.RecipeID, entry.Name = &e.Meal.ID, e.Meal.Name
			} else if e.CustomMeal == "" {
				continue
			}
			if e.MealType == models.MealTypeDinner {
				day.DinnerEmpty = false
			}
			day.Entries = append(day.Entries, entry)
		}
		out.Days = append(out.Days, day)
	}
	return out, nil
}

// parseRange reads an optional range of YYYY-MM-DD dates, both ends included,
// of at most maxDays days. The start defaults to today, by the server's clock,
// and the end to six days after the start. The dates are returned in UTC, where
// no clock change can add or lose a day.
func parseRange(start, end string, maxDays int) (first, last time.Time, err error) {
	if start == "" {
		start = time.Now().Format(time.DateOnly)
	}
	if first, err = parseDate("start_date", start); err != nil {
		return first, last, err
	}
	last = first.AddDate(0, 0, defaultRangeDays-1)
	if end != "" {
		if last, err = parseDate("end_date", end); err != nil {
			return first, last, err
		}
	}
	if last.Before(first) {
		return first, last, fmt.Errorf("end_date %s is before start_date %s; use an end_date on or after it", end, start)
	}
	// Not Sub: a time.Duration cannot hold more than about 290 years.
	if days := (last.Unix()-first.Unix())/(24*60*60) + 1; days > int64(maxDays) {
		return first, last, fmt.Errorf("the range is %d days; the most is %d, so use a later start_date or an earlier end_date", days, maxDays)
	}
	return first, last, nil
}

func parseDate(field, value string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s %q is not a date; use YYYY-MM-DD", field, value)
	}
	return d, nil
}
