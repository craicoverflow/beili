package mcpserver

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

var errHistoryInternal = errors.New("could not read the meal history because of an internal error")

type getMealHistoryInput struct {
	MealType string `json:"meal_type,omitempty" jsonschema:"one of breakfast, lunch, dinner, snack, side, other; omit for all"`
	Category string `json:"category,omitempty" jsonschema:"one of main, toddler, baking, drink; omit for all"`
	Limit    int    `json:"limit,omitempty" jsonschema:"recipes per page, default 20, maximum 50"`
	Offset   int    `json:"offset,omitempty" jsonschema:"number of recipes to skip, for paging"`
}

type getMealHistoryOutput struct {
	Recipes []recipeHistory `json:"recipes" jsonschema:"longest not had first, then those never had"`
	HasMore bool            `json:"has_more" jsonschema:"true when a later offset would return more recipes"`
}

type recipeHistory struct {
	ID            string            `json:"id" jsonschema:"id of the newest version, for get_recipe"`
	Name          string            `json:"name"`
	Category      models.Category   `json:"category"`
	MealTypes     []models.MealType `json:"meal_types"`
	TimesPlanned  int               `json:"times_planned" jsonschema:"days before today, not counting leftovers"`
	LastPlanned   *string           `json:"last_planned" jsonschema:"YYYY-MM-DD, before today"`
	TimesCooked   int               `json:"times_cooked" jsonschema:"times marked as cooked"`
	LastCooked    *string           `json:"last_cooked" jsonschema:"YYYY-MM-DD"`
	LastHad       *string           `json:"last_had" jsonschema:"later of last_planned and last_cooked; null when never had"`
	NextPlanned   *string           `json:"next_planned" jsonschema:"YYYY-MM-DD, today or later"`
	AverageRating *float64          `json:"average_rating" jsonschema:"null when nobody has rated it"`
	RatingCount   int               `json:"rating_count"`
}

func addHistoryTools(server *mcp.Server, mealStore *store.MealStore) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_meal_history",
		Description: "Say how often and when each Béilí recipe was planned and cooked and how it was rated, " +
			"counting all its versions, longest not had first. Use it to suggest meals not had lately.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getMealHistoryInput) (*mcp.CallToolResult, getMealHistoryOutput, error) {
		out, err := getMealHistory(ctx, mealStore, in)
		return nil, out, err
	})
}

func getMealHistory(ctx context.Context, mealStore *store.MealStore, in getMealHistoryInput) (getMealHistoryOutput, error) {
	limit, offset := clampPage(in.Limit, in.Offset)
	history, hasMore, err := mealStore.History(ctx, time.Now(), store.HistoryFilters{
		MealType: in.MealType,
		Category: in.Category,
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		slog.Error("mcp get_meal_history", "err", err)
		return getMealHistoryOutput{}, errHistoryInternal
	}

	out := getMealHistoryOutput{Recipes: make([]recipeHistory, len(history)), HasMore: hasMore}
	for i, h := range history {
		out.Recipes[i] = recipeHistory{
			ID:            h.ID,
			Name:          h.Name,
			Category:      h.Category,
			MealTypes:     orEmpty(h.MealTypes),
			TimesPlanned:  h.TimesPlanned,
			LastPlanned:   h.LastPlanned,
			TimesCooked:   h.TimesCooked,
			LastCooked:    h.LastCooked,
			LastHad:       h.LastHad,
			NextPlanned:   h.NextPlanned,
			AverageRating: h.AverageRating,
			RatingCount:   h.RatingCount,
		}
	}
	return out, nil
}
