package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/ingredient"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

// maxNameLength matches the limit on the web form.
const maxNameLength = 200

// errNotSaved hides database details from the client; the cause is logged.
var errNotSaved = errors.New("could not save the proposal because of an internal error")

// Every optional field needs omitempty, or the SDK's schema marks it required.
type proposeEditInput struct {
	ID           string            `json:"id" jsonschema:"recipe id from list_recipes"`
	Summary      string            `json:"summary" jsonschema:"one line describing the change, shown to the reviewer"`
	Name         *string           `json:"name,omitempty"`
	Description  *string           `json:"description,omitempty" jsonschema:"empty string clears it"`
	Cuisine      *string           `json:"cuisine,omitempty" jsonschema:"empty string clears it"`
	Notes        *string           `json:"notes,omitempty" jsonschema:"empty string clears it"`
	Category     *string           `json:"category,omitempty" jsonschema:"one of main, toddler, baking, drink"`
	MealTypes    *[]string         `json:"meal_types,omitempty" jsonschema:"replaces the list; each one of breakfast, lunch, dinner, snack, side, other"`
	PrepTime     *int              `json:"prep_time,omitempty" jsonschema:"minutes"`
	CookTime     *int              `json:"cook_time,omitempty" jsonschema:"minutes"`
	Servings     *int              `json:"servings,omitempty"`
	Clear        []string          `json:"clear,omitempty" jsonschema:"numeric fields to unset: prep_time, cook_time, servings"`
	Ingredients  *[]EditIngredient `json:"ingredients,omitempty" jsonschema:"replaces the whole list, in order"`
	Instructions *[]string         `json:"instructions,omitempty" jsonschema:"replaces all steps, in order"`
}

// EditIngredient is one line of a replacement ingredient list: either Keep, or
// a new ingredient described by the other fields.
type EditIngredient struct {
	Keep *string  `json:"keep,omitempty" jsonschema:"an existing ingredient line, copied exactly; use alone to leave that line as it is"`
	Qty  *float64 `json:"qty,omitempty" jsonschema:"omit for no amount"`
	Unit *string  `json:"unit,omitempty" jsonschema:"g, kg, ml, cl, dl, l, tsp, tbsp, a count unit such as clove or tin, or omit"`
	Name *string  `json:"name,omitempty" jsonschema:"ingredient name without the amount"`
	Prep *string  `json:"prep,omitempty" jsonschema:"preparation in words, with no numbers"`
}

type proposalOutput struct {
	ID      string `json:"id" jsonschema:"proposal id"`
	Message string `json:"message"`
}

func addWriteTools(server *mcp.Server, publicURL string, mealStore *store.MealStore, proposalStore *store.ProposalStore) {
	notDestructive := false
	mcp.AddTool(server, &mcp.Tool{
		Name: "propose_edit",
		Description: "Propose changes to a Béilí recipe. Nothing changes until a person approves the proposal in Béilí. " +
			"Send only the fields to change. Use metric units, and Celsius for temperatures in instructions. " +
			"Ingredient quantities must be for the recipe's current servings, or for the new servings if you change it in the same edit. " +
			"Call get_recipe first, and use keep for ingredient lines that stay the same.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in proposeEditInput) (*mcp.CallToolResult, proposalOutput, error) {
		p, err := proposeEdit(ctx, mealStore, proposalStore, in)
		if err != nil {
			return nil, proposalOutput{}, err
		}
		return nil, proposalResult(publicURL, p.ID), nil
	})
}

// proposalResult tells the client where to review a proposal. The host is never
// guessed from the request, which a proxy may have rewritten.
func proposalResult(publicURL, id string) proposalOutput {
	msg := "Saved for review; nothing has changed yet. "
	if publicURL == "" {
		msg += "Open Pending in Béilí to approve it."
	} else {
		msg += "Review it at " + strings.TrimRight(publicURL, "/") + "/proposals/" + id
	}
	return proposalOutput{ID: id, Message: msg}
}

func proposeEdit(ctx context.Context, mealStore *store.MealStore, proposalStore *store.ProposalStore, in proposeEditInput) (*models.Proposal, error) {
	summary := strings.TrimSpace(in.Summary)
	if summary == "" || strings.ContainsAny(summary, "\r\n") {
		return nil, errors.New("summary must be a single line describing the change")
	}

	meal, err := mealStore.GetByID(ctx, in.ID, "")
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no recipe with id %q; use list_recipes to find valid ids", in.ID)
	}
	if err != nil {
		slog.Error("mcp propose_edit", "id", in.ID, "err", err)
		return nil, errNotSaved
	}

	payload, err := editPayload(meal, in)
	if err != nil {
		return nil, err
	}
	edited := *meal
	store.ApplyEditPayload(&edited, payload)
	if sameEditableFields(meal, &edited) {
		return nil, errors.New("this would not change the recipe, so nothing was proposed")
	}

	p := &models.Proposal{
		Kind:          models.ProposalKindEdit,
		MealID:        &meal.ID,
		BaseUpdatedAt: &meal.UpdatedAt,
		Summary:       summary,
	}
	if err := p.SetPayload(payload); err != nil {
		slog.Error("mcp propose_edit payload", "id", in.ID, "err", err)
		return nil, errNotSaved
	}
	if err := createProposal(ctx, proposalStore, p); err != nil {
		return nil, err
	}
	return p, nil
}

func createProposal(ctx context.Context, proposalStore *store.ProposalStore, p *models.Proposal) error {
	err := proposalStore.Create(ctx, p)
	if errors.Is(err, store.ErrTooManyProposals) {
		return fmt.Errorf("%d proposals are already waiting; ask the user to approve or discard some under Pending in Béilí, then try again", store.MaxPendingProposals)
	}
	if err != nil {
		slog.Error("mcp create proposal", "err", err)
		return errNotSaved
	}
	return nil
}

// editPayload validates the input against the recipe and converts it to the
// stored form.
func editPayload(meal *models.Meal, in proposeEditInput) (models.EditProposalPayload, error) {
	p := models.EditProposalPayload{
		Name:        trimmed(in.Name),
		Description: trimmed(in.Description),
		Cuisine:     trimmed(in.Cuisine),
		Notes:       trimmed(in.Notes),
		PrepTime:    in.PrepTime,
		CookTime:    in.CookTime,
		Servings:    in.Servings,
		Clear:       in.Clear,
	}

	if p.Name != nil && (*p.Name == "" || len(*p.Name) > maxNameLength) {
		return p, fmt.Errorf("name must be between 1 and %d characters", maxNameLength)
	}
	if in.Category != nil {
		c := models.Category(*in.Category)
		if !slices.Contains(models.AllCategories, c) {
			return p, fmt.Errorf("unknown category %q: use one of %v", c, models.AllCategories)
		}
		p.Category = &c
	}
	if in.MealTypes != nil {
		// Non-nil even when empty, or it would be stored as "leave unchanged".
		types := models.MealTypes{}
		for _, s := range *in.MealTypes {
			mt := models.MealType(s)
			if !slices.Contains(models.AllMealTypes, mt) {
				return p, fmt.Errorf("unknown meal type %q: use one of %v", s, models.AllMealTypes)
			}
			types = append(types, mt)
		}
		p.MealTypes = &types
	}

	if p.PrepTime != nil && *p.PrepTime < 0 {
		return p, errors.New("prep_time cannot be negative")
	}
	if p.CookTime != nil && *p.CookTime < 0 {
		return p, errors.New("cook_time cannot be negative")
	}
	if p.Servings != nil && *p.Servings < 1 {
		return p, errors.New("servings must be at least 1")
	}
	set := map[string]bool{"prep_time": p.PrepTime != nil, "cook_time": p.CookTime != nil, "servings": p.Servings != nil}
	for _, field := range p.Clear {
		isSet, known := set[field]
		if !known {
			return p, fmt.Errorf("cannot clear %q: clear takes prep_time, cook_time or servings", field)
		}
		if isSet {
			return p, fmt.Errorf("%s is both set and cleared: do one or the other", field)
		}
	}

	if in.Ingredients != nil {
		lines, err := ingredientLines(meal.Ingredients, *in.Ingredients)
		if err != nil {
			return p, err
		}
		p.Ingredients = &lines
	}
	if in.Instructions != nil {
		steps := models.StringList{}
		for _, s := range *in.Instructions {
			if s = strings.TrimSpace(s); s != "" {
				steps = append(steps, s)
			}
		}
		p.Instructions = &steps
	}
	return p, nil
}

// ingredientLines builds the replacement list. Kept lines are copied as they
// are, since re-canonicalising one could drop a prep note containing digits.
func ingredientLines(current []string, items []EditIngredient) (models.StringList, error) {
	if len(items) == 0 {
		return nil, errors.New("ingredients cannot be empty: omit it to leave them unchanged")
	}
	lines := make(models.StringList, len(items))
	for i, item := range items {
		if item.Keep != nil {
			if item.Qty != nil || item.Unit != nil || item.Name != nil || item.Prep != nil {
				return nil, fmt.Errorf("ingredient %q: use keep on its own, or qty, unit, name and prep without it", *item.Keep)
			}
			if !slices.Contains(current, *item.Keep) {
				return nil, fmt.Errorf("keep %q matches no ingredient in the recipe: copy a line exactly from get_recipe", *item.Keep)
			}
			lines[i] = *item.Keep
			continue
		}
		parsed := ingredient.Parsed{
			Qty:  deref(item.Qty),
			Unit: deref(item.Unit),
			Name: deref(item.Name),
			Prep: deref(item.Prep),
		}
		if err := ingredient.Validate(parsed); err != nil {
			return nil, err
		}
		lines[i] = ingredient.Canonical(parsed)
	}
	return lines, nil
}

func sameEditableFields(a, b *models.Meal) bool {
	return a.Name == b.Name &&
		a.Description == b.Description &&
		a.Category == b.Category &&
		slices.Equal(a.MealTypes, b.MealTypes) &&
		a.Cuisine == b.Cuisine &&
		a.Notes == b.Notes &&
		sameInt(a.PrepTime, b.PrepTime) &&
		sameInt(a.CookTime, b.CookTime) &&
		sameInt(a.Servings, b.Servings) &&
		slices.Equal(a.Ingredients, b.Ingredients) &&
		slices.Equal(a.Instructions, b.Instructions)
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func trimmed(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	return &t
}

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}
