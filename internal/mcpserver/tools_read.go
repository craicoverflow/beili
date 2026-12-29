package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

const (
	defaultListLimit = 20
	maxListLimit     = 50
)

// errInternal hides database details from the client; the cause is logged.
var errInternal = errors.New("could not read recipes because of an internal error")

type listRecipesInput struct {
	Query    string `json:"query,omitempty" jsonschema:"full-text search over name, description, ingredients and cuisine; supports AND, OR, quoted phrases and parentheses"`
	Category string `json:"category,omitempty" jsonschema:"one of main, toddler, baking, drink; omit for all"`
	MealType string `json:"meal_type,omitempty" jsonschema:"one of breakfast, lunch, dinner, snack, side, other; omit for all"`
	Limit    int    `json:"limit,omitempty" jsonschema:"recipes per page, default 20, maximum 50"`
	Offset   int    `json:"offset,omitempty" jsonschema:"number of recipes to skip, for paging"`
}

type listRecipesOutput struct {
	Recipes []recipeSummary `json:"recipes"`
	HasMore bool            `json:"has_more" jsonschema:"true when a later offset would return more recipes"`
}

type recipeSummary struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Category      models.Category   `json:"category"`
	MealTypes     []models.MealType `json:"meal_types"`
	Cuisine       string            `json:"cuisine"`
	PrepTime      *int              `json:"prep_time" jsonschema:"minutes"`
	CookTime      *int              `json:"cook_time" jsonschema:"minutes"`
	Servings      *int              `json:"servings"`
	AverageRating *float64          `json:"average_rating" jsonschema:"null when nobody has rated it"`
	LastCooked    *string           `json:"last_cooked" jsonschema:"YYYY-MM-DD"`
	Version       int               `json:"version"`
	Superseded    bool              `json:"superseded" jsonschema:"true when a newer version of this recipe exists"`
}

type getRecipeInput struct {
	ID string `json:"id" jsonschema:"recipe id from list_recipes"`
}

type recipeDetail struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Category      models.Category   `json:"category"`
	MealTypes     []models.MealType `json:"meal_types"`
	Cuisine       string            `json:"cuisine"`
	PrepTime      *int              `json:"prep_time" jsonschema:"minutes"`
	CookTime      *int              `json:"cook_time" jsonschema:"minutes"`
	Servings      *int              `json:"servings"`
	Ingredients   []string          `json:"ingredients"`
	Instructions  []string          `json:"instructions"`
	ImageURL      string            `json:"image_url"`
	Notes         string            `json:"notes"`
	AverageRating *float64          `json:"average_rating" jsonschema:"null when nobody has rated it"`
	RatingCount   int               `json:"rating_count"`
	LastCooked    *string           `json:"last_cooked" jsonschema:"YYYY-MM-DD"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
	Sources       []recipeSource    `json:"sources"`
	Version       int               `json:"version" jsonschema:"1 for an original, one more than its parent for a revision"`
	ParentMealID  *string           `json:"parent_meal_id" jsonschema:"recipe this one was revised from"`
	ForkCount     int               `json:"fork_count" jsonschema:"number of newer versions made from this one"`
	CookingNotes  []cookingNote     `json:"cooking_notes" jsonschema:"feedback on this recipe and the versions it came from, oldest first"`
}

type recipeSource struct {
	Type          models.SourceType `json:"type"`
	Title         string            `json:"title"`
	URL           string            `json:"url"`
	PageReference string            `json:"page_reference"`
	Notes         string            `json:"notes"`
}

type cookingNote struct {
	ID        string    `json:"id"`
	MealID    string    `json:"meal_id" jsonschema:"the version this note was left on"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

func addReadTools(server *mcp.Server, mealStore *store.MealStore) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_recipes",
		Description: "Search or browse the recipes saved in Béilí. Returns summaries; use get_recipe for ingredients and instructions.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listRecipesInput) (*mcp.CallToolResult, listRecipesOutput, error) {
		out, err := listRecipes(ctx, mealStore, in)
		return nil, out, err
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_recipe",
		Description: "Get one Béilí recipe in full, with its sources, version history and cooking notes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getRecipeInput) (*mcp.CallToolResult, recipeDetail, error) {
		out, err := getRecipe(ctx, mealStore, in.ID)
		return nil, out, err
	})
}

func listRecipes(ctx context.Context, mealStore *store.MealStore, in listRecipesInput) (listRecipesOutput, error) {
	filters := store.ListFilters{
		Query:    in.Query,
		Category: in.Category,
		MealType: in.MealType,
	}
	filters.Limit, filters.Offset = clampPage(in.Limit, in.Offset)
	if filters.Category == "" {
		// The store reads "" as main only, which would silently hide recipes.
		filters.Category = "all"
	}

	meals, hasMore, err := mealStore.Page(ctx, filters)
	if err != nil {
		slog.Error("mcp list_recipes", "err", err)
		return listRecipesOutput{}, errInternal
	}

	out := listRecipesOutput{Recipes: make([]recipeSummary, len(meals)), HasMore: hasMore}
	for i, m := range meals {
		out.Recipes[i] = recipeSummary{
			ID:            m.ID,
			Name:          m.Name,
			Category:      m.Category,
			MealTypes:     orEmpty(m.MealTypes),
			Cuisine:       m.Cuisine,
			PrepTime:      m.PrepTime,
			CookTime:      m.CookTime,
			Servings:      m.Servings,
			AverageRating: averageRating(&m),
			LastCooked:    m.LastCooked,
			Version:       m.Version,
			Superseded:    m.ForkCount > 0,
		}
	}
	return out, nil
}

func getRecipe(ctx context.Context, mealStore *store.MealStore, id string) (recipeDetail, error) {
	m, err := mealStore.GetByID(ctx, id, "")
	if errors.Is(err, sql.ErrNoRows) {
		return recipeDetail{}, fmt.Errorf("no recipe with id %q; use list_recipes to find valid ids", id)
	}
	if err != nil {
		slog.Error("mcp get_recipe", "id", id, "err", err)
		return recipeDetail{}, errInternal
	}
	feedback, err := mealStore.LineageFeedback(ctx, id)
	if err != nil {
		slog.Error("mcp get_recipe feedback", "id", id, "err", err)
		return recipeDetail{}, errInternal
	}

	out := recipeDetail{
		ID:            m.ID,
		Name:          m.Name,
		Description:   m.Description,
		Category:      m.Category,
		MealTypes:     orEmpty(m.MealTypes),
		Cuisine:       m.Cuisine,
		PrepTime:      m.PrepTime,
		CookTime:      m.CookTime,
		Servings:      m.Servings,
		Ingredients:   orEmpty(m.Ingredients),
		Instructions:  orEmpty(m.Instructions),
		ImageURL:      m.ImageURL,
		Notes:         m.Notes,
		AverageRating: averageRating(m),
		RatingCount:   m.RatingCount,
		LastCooked:    m.LastCooked,
		CreatedAt:     m.CreatedAt,
		UpdatedAt:     m.UpdatedAt,
		Sources:       make([]recipeSource, len(m.Sources)),
		Version:       m.Version,
		ParentMealID:  m.ParentMealID,
		ForkCount:     m.ForkCount,
		CookingNotes:  make([]cookingNote, len(feedback)),
	}
	for i, s := range m.Sources {
		out.Sources[i] = recipeSource{Type: s.Type, Title: s.Title, URL: s.URL, PageReference: s.PageReference, Notes: s.Notes}
	}
	for i, f := range feedback {
		out.CookingNotes[i] = cookingNote{ID: f.ID, MealID: f.MealID, Body: f.Body, CreatedAt: f.CreatedAt}
	}
	return out, nil
}

// clampPage applies the default and maximum page size to a requested page.
func clampPage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	return min(limit, maxListLimit), max(offset, 0)
}

// averageRating distinguishes "unrated" from a rating of zero.
func averageRating(m *models.Meal) *float64 {
	if m.RatingCount == 0 {
		return nil
	}
	return &m.AverageRating
}

// orEmpty makes a missing list encode as [] rather than null.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
