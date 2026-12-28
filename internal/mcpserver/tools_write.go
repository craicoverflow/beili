package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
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

type proposeImportInput struct {
	Name         string            `json:"name"`
	Servings     *int              `json:"servings" jsonschema:"the number the source gives; do not rescale"`
	Ingredients  []IngredientInput `json:"ingredients" jsonschema:"in order, with quantities for that number of servings"`
	Instructions []string          `json:"instructions" jsonschema:"one step each, temperatures in Celsius"`
	Description  string            `json:"description,omitempty"`
	Category     string            `json:"category,omitempty" jsonschema:"one of main, toddler, baking, drink; default main"`
	MealTypes    []string          `json:"meal_types,omitempty" jsonschema:"each one of breakfast, lunch, dinner, snack, side, other"`
	Cuisine      string            `json:"cuisine,omitempty"`
	PrepTime     *int              `json:"prep_time,omitempty" jsonschema:"minutes"`
	CookTime     *int              `json:"cook_time,omitempty" jsonschema:"minutes"`
	Notes        string            `json:"notes,omitempty"`
	ImageURL     string            `json:"image_url,omitempty" jsonschema:"http or https"`
	Sources      []SourceInput     `json:"sources,omitempty" jsonschema:"where the recipe came from; omit for pasted text"`
}

// IngredientInput is one ingredient of a new recipe.
type IngredientInput struct {
	Qty  float64 `json:"qty,omitempty" jsonschema:"omit for no amount"`
	Unit string  `json:"unit,omitempty" jsonschema:"g, kg, ml, cl, dl, l, tsp, tbsp, a count unit such as clove or tin, or omit"`
	Name string  `json:"name" jsonschema:"ingredient name without the amount"`
	Prep string  `json:"prep,omitempty" jsonschema:"preparation in words, with no numbers"`
}

// SourceInput is a reference for a new recipe. It needs a title or a URL.
type SourceInput struct {
	Type          string `json:"type" jsonschema:"one of url, book, youtube, instagram, other"`
	Title         string `json:"title,omitempty"`
	URL           string `json:"url,omitempty" jsonschema:"http or https"`
	PageReference string `json:"page_reference,omitempty" jsonschema:"for a book, e.g. p. 47"`
	Notes         string `json:"notes,omitempty"`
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

	mcp.AddTool(server, &mcp.Tool{
		Name: "propose_import",
		Description: "Propose adding a new recipe to Béilí. It is not saved as a recipe until a person approves the proposal in Béilí. " +
			"Use metric units, and Celsius for temperatures in instructions. " +
			"Keep the source's servings, with ingredient quantities for exactly that number; do not rescale.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in proposeImportInput) (*mcp.CallToolResult, proposalOutput, error) {
		p, err := proposeImport(ctx, mealStore, proposalStore, in)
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

func proposeImport(ctx context.Context, mealStore *store.MealStore, proposalStore *store.ProposalStore, in proposeImportInput) (*models.Proposal, error) {
	payload, err := importPayload(in)
	if err != nil {
		return nil, err
	}
	for _, src := range payload.Sources {
		if src.URL == "" {
			continue
		}
		existing, err := mealStore.GetBySourceURL(ctx, src.URL)
		if err == nil {
			return nil, fmt.Errorf("a recipe from %s is already saved, with id %q; use propose_edit to change it", src.URL, existing.ID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Error("mcp propose_import duplicate check", "err", err)
			return nil, errNotSaved
		}
	}

	p := &models.Proposal{Kind: models.ProposalKindImport}
	if err := p.SetPayload(payload); err != nil {
		slog.Error("mcp propose_import payload", "err", err)
		return nil, errNotSaved
	}
	if err := createProposal(ctx, proposalStore, p); err != nil {
		return nil, err
	}
	return p, nil
}

// importPayload validates a new recipe and converts it to the stored form.
func importPayload(in proposeImportInput) (models.ImportProposalPayload, error) {
	p := models.ImportProposalPayload{
		Name:        strings.TrimSpace(in.Name),
		Description: strings.TrimSpace(in.Description),
		Category:    models.CategoryMain,
		Cuisine:     strings.TrimSpace(in.Cuisine),
		PrepTime:    in.PrepTime,
		CookTime:    in.CookTime,
		Servings:    in.Servings,
		ImageURL:    strings.TrimSpace(in.ImageURL),
		Notes:       strings.TrimSpace(in.Notes),
	}

	if err := checkName(p.Name); err != nil {
		return p, err
	}
	if p.Servings == nil {
		return p, errors.New("servings is required: give the number the source says")
	}
	if err := checkNumbers(p.PrepTime, p.CookTime, p.Servings); err != nil {
		return p, err
	}
	var err error
	if in.Category != "" {
		if p.Category, err = parseCategory(in.Category); err != nil {
			return p, err
		}
	}
	if p.MealTypes, err = parseMealTypes(in.MealTypes); err != nil {
		return p, err
	}

	if len(in.Ingredients) == 0 {
		return p, errors.New("ingredients cannot be empty")
	}
	for _, item := range in.Ingredients {
		line, err := ingredientLine(ingredient.Parsed{Qty: item.Qty, Unit: item.Unit, Name: item.Name, Prep: item.Prep})
		if err != nil {
			return p, err
		}
		p.Ingredients = append(p.Ingredients, line)
	}
	if p.Instructions = steps(in.Instructions); len(p.Instructions) == 0 {
		return p, errors.New("instructions cannot be empty")
	}

	if p.ImageURL != "" {
		if err := validateHTTPURL(p.ImageURL); err != nil {
			return p, fmt.Errorf("image_url: %w", err)
		}
	}
	for _, s := range in.Sources {
		src := models.Source{
			Type:          models.SourceType(s.Type),
			Title:         strings.TrimSpace(s.Title),
			URL:           strings.TrimSpace(s.URL),
			PageReference: strings.TrimSpace(s.PageReference),
			Notes:         strings.TrimSpace(s.Notes),
		}
		if !slices.Contains(models.AllSourceTypes, src.Type) {
			return p, fmt.Errorf("unknown source type %q: use one of %v", s.Type, models.AllSourceTypes)
		}
		if src.Title == "" && src.URL == "" {
			return p, errors.New("each source needs a title or a url")
		}
		if src.URL != "" {
			if err := validateHTTPURL(src.URL); err != nil {
				return p, fmt.Errorf("source url: %w", err)
			}
		}
		p.Sources = append(p.Sources, src)
	}
	return p, nil
}

// validateHTTPURL guards against URLs that would be unsafe to render as links,
// such as javascript: or data:.
func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("%q is not a full http or https URL", raw)
	}
	return nil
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

	if p.Name != nil {
		if err := checkName(*p.Name); err != nil {
			return p, err
		}
	}
	if in.Category != nil {
		c, err := parseCategory(*in.Category)
		if err != nil {
			return p, err
		}
		p.Category = &c
	}
	if in.MealTypes != nil {
		types, err := parseMealTypes(*in.MealTypes)
		if err != nil {
			return p, err
		}
		p.MealTypes = &types
	}
	if err := checkNumbers(p.PrepTime, p.CookTime, p.Servings); err != nil {
		return p, err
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
		list := steps(*in.Instructions)
		p.Instructions = &list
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
		line, err := ingredientLine(parsed)
		if err != nil {
			return nil, err
		}
		lines[i] = line
	}
	return lines, nil
}

// ingredientLine validates before formatting, because Canonical silently alters
// input it cannot represent.
func ingredientLine(p ingredient.Parsed) (string, error) {
	if err := ingredient.Validate(p); err != nil {
		return "", err
	}
	return ingredient.Canonical(p), nil
}

func checkName(name string) error {
	if name == "" || len(name) > maxNameLength {
		return fmt.Errorf("name must be between 1 and %d characters", maxNameLength)
	}
	return nil
}

func parseCategory(s string) (models.Category, error) {
	c := models.Category(s)
	if !slices.Contains(models.AllCategories, c) {
		return "", fmt.Errorf("unknown category %q: use one of %v", s, models.AllCategories)
	}
	return c, nil
}

// parseMealTypes returns a non-nil list even when empty, or an edit would store
// it as "leave unchanged".
func parseMealTypes(in []string) (models.MealTypes, error) {
	types := models.MealTypes{}
	for _, s := range in {
		mt := models.MealType(s)
		if !slices.Contains(models.AllMealTypes, mt) {
			return nil, fmt.Errorf("unknown meal type %q: use one of %v", s, models.AllMealTypes)
		}
		types = append(types, mt)
	}
	return types, nil
}

func checkNumbers(prepTime, cookTime, servings *int) error {
	switch {
	case prepTime != nil && *prepTime < 0:
		return errors.New("prep_time cannot be negative")
	case cookTime != nil && *cookTime < 0:
		return errors.New("cook_time cannot be negative")
	case servings != nil && *servings < 1:
		return errors.New("servings must be at least 1")
	}
	return nil
}

// steps trims instructions and drops blank ones.
func steps(in []string) models.StringList {
	out := models.StringList{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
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
