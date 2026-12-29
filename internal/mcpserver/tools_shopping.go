package mcpserver

import (
	"context"
	"errors"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/shopping"
	"github.com/craicoverflow/beili/internal/store"
)

// maxShoppingDays is a month, counting both ends.
const maxShoppingDays = 31

const (
	messageListNotSetUp   = "OurGroceries is not set up, so what is already on the list was not checked."
	messageListUnreadable = "The OurGroceries list could not be read, so what is already on it was not checked. Try again later."
)

var errShoppingInternal = errors.New("could not build the shopping list because of an internal error")

type previewShoppingListInput struct {
	StartDate string `json:"start_date,omitempty" jsonschema:"first day, YYYY-MM-DD; default today"`
	EndDate   string `json:"end_date,omitempty" jsonschema:"last day, included, YYYY-MM-DD; default six days after start_date; at most 31 days in all"`
}

type previewShoppingListOutput struct {
	Items                   []previewItem `json:"items" jsonschema:"every ingredient the planned recipes need, added up across recipes"`
	MealsWithoutIngredients []string      `json:"meals_without_ingredients" jsonschema:"planned meals the items do not cover"`
	ListChecked             bool          `json:"list_checked" jsonschema:"false when the OurGroceries list was not read"`
	Message                 string        `json:"message,omitempty" jsonschema:"why the list was not checked"`
}

type previewItem struct {
	Name   string   `json:"name"`
	Needed string   `json:"needed" jsonschema:"amount the plan needs; empty when the recipes give none"`
	OnList string   `json:"on_list" jsonschema:"amount already on the OurGroceries list; empty when none can be read"`
	ToAdd  string   `json:"to_add" jsonschema:"amount still to be bought; empty when there is none"`
	Status string   `json:"status,omitempty" jsonschema:"add: not on the list. covered: the list has enough. top_up: the list has some but not enough. check: it is on the list but the amounts can't be compared, so ask the user whether there is enough. Absent when the list was not checked"`
	Meals  []string `json:"meals" jsonschema:"planned meals that use it"`
}

func addShoppingTools(server *mcp.Server, cfg config.Config, planStore *store.PlanStore, mealStore *store.MealStore, og *ourgroceries.Client) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "preview_shopping_list",
		Description: "See what the meals planned in a date range need and what is already on the shared OurGroceries list, by default for the seven days from today. " +
			"Changes nothing. A status of check means the amounts can't be compared.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in previewShoppingListInput) (*mcp.CallToolResult, previewShoppingListOutput, error) {
		out, err := previewShoppingList(ctx, cfg, planStore, mealStore, og, in)
		return nil, out, err
	})
}

func previewShoppingList(ctx context.Context, cfg config.Config, planStore *store.PlanStore, mealStore *store.MealStore, og *ourgroceries.Client, in previewShoppingListInput) (previewShoppingListOutput, error) {
	start, end, err := parseRange(in.StartDate, in.EndDate, maxShoppingDays)
	if err != nil {
		return previewShoppingListOutput{}, err
	}
	list, err := shopping.ForRange(ctx, planStore, mealStore, start, end)
	if err != nil {
		slog.Error("mcp preview_shopping_list", "err", err)
		return previewShoppingListOutput{}, errShoppingInternal
	}

	out := previewShoppingListOutput{
		Items:                   make([]previewItem, len(list.Items)),
		MealsWithoutIngredients: orEmpty(list.MealsWithoutIngredients),
	}
	for i, it := range list.Items {
		out.Items[i] = previewItem{Name: it.Name, Needed: it.Needed.String(), Meals: orEmpty(it.Meals)}
	}

	if og == nil || !cfg.OurGroceriesConfigured() {
		out.Message = messageListNotSetUp
		return out, nil
	}
	onList, err := og.GetList(ctx, cfg.OurGroceriesListID)
	if err != nil {
		slog.Error("mcp preview_shopping_list: read OurGroceries list", "err", err)
		out.Message = messageListUnreadable
		return out, nil
	}

	out.ListChecked = true
	for i, c := range shopping.Compare(list.Items, onList) {
		out.Items[i].OnList = c.OnList.String()
		out.Items[i].ToAdd = c.ToAdd.String()
		out.Items[i].Status = string(c.Status)
	}
	return out, nil
}
