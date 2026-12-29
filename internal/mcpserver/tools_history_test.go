package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/craicoverflow/beili/internal/models"
)

type historyResult struct {
	Recipes []map[string]any `json:"recipes"`
	HasMore bool             `json:"has_more"`
}

func (r historyResult) names() []string {
	names := []string{}
	for _, m := range r.Recipes {
		names = append(names, m["name"].(string))
	}
	return names
}

func (s *testServer) history(args map[string]any) historyResult {
	s.t.Helper()
	res := s.callTool("get_meal_history", args)
	if res.IsError {
		s.t.Fatalf("get_meal_history(%v): tool error %+v", args, res.Content)
	}
	var out historyResult
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func TestGetMealHistory_PlannedNeverCooked(t *testing.T) {
	s := newTestServer(t)
	curry := s.create(models.Meal{Name: "Curry", MealTypes: models.MealTypes{models.MealTypeDinner}})
	s.plan(models.MealPlanEntry{Date: day(-7), MealType: models.MealTypeDinner, MealID: &curry.ID})
	s.plan(models.MealPlanEntry{Date: day(-6), MealType: models.MealTypeDinner, MealID: &curry.ID, IsLeftover: true})
	s.plan(models.MealPlanEntry{Date: day(0), MealType: models.MealTypeDinner, MealID: &curry.ID})
	s.plan(models.MealPlanEntry{Date: day(3), MealType: models.MealTypeDinner, MealID: &curry.ID})

	wantJSON(t, s.history(map[string]any{}).Recipes, fmt.Sprintf(`[{
		"id":%q,"name":"Curry","category":"main","meal_types":["dinner"],
		"times_planned":1,"last_planned":%q,"times_cooked":0,"last_cooked":null,
		"last_had":%q,"next_planned":%q,"average_rating":null,"rating_count":0}]`,
		curry.ID, day(-7), day(-7), day(0)))
}

func TestGetMealHistory_Revised(t *testing.T) {
	s := newTestServer(t)
	original := s.create(models.Meal{Name: "Stew"})
	s.plan(models.MealPlanEntry{Date: day(-7), MealType: models.MealTypeDinner, MealID: &original.ID})
	revision := s.create(models.Meal{Name: "Stew, hot", ParentMealID: &original.ID})

	got := s.history(map[string]any{}).Recipes
	if len(got) != 1 || got[0]["id"] != revision.ID || got[0]["last_had"] != day(-7) {
		t.Fatalf("got %v, want only the revision, had %s", got, day(-7))
	}
	if types, ok := got[0]["meal_types"].([]any); !ok || len(types) != 0 {
		t.Errorf("meal_types: got %v, want []", got[0]["meal_types"])
	}
}

func TestGetMealHistory_FiltersAndPaging(t *testing.T) {
	s := newTestServer(t)
	if got := s.history(map[string]any{}); got.Recipes == nil || len(got.Recipes) != 0 || got.HasMore {
		t.Errorf("no recipes: got %+v, want an empty list", got)
	}
	for i := range 51 {
		s.create(models.Meal{Name: fmt.Sprintf("Meal %02d", i), MealTypes: models.MealTypes{models.MealTypeDinner}})
	}
	cake := s.create(models.Meal{Name: "Cake", Category: models.CategoryBaking, MealTypes: models.MealTypes{models.MealTypeSnack}})
	if err := s.meals.LogCooked(context.Background(), cake.ID); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		args    map[string]any
		count   int
		first   string
		hasMore bool
	}{
		{map[string]any{}, 20, "Cake", true},
		{map[string]any{"limit": 100}, 50, "Cake", true},
		{map[string]any{"limit": 50, "offset": 50}, 2, "Meal 49", false},
		{map[string]any{"category": "baking"}, 1, "Cake", false},
		{map[string]any{"meal_type": "dinner", "limit": 1, "offset": -3}, 1, "Meal 00", true},
	} {
		got := s.history(tt.args)
		names := got.names()
		if len(names) != tt.count || got.HasMore != tt.hasMore || !slices.Equal(names[:1], []string{tt.first}) {
			t.Errorf("%v: got %d from %v, has_more %v; want %d from %s, %v",
				tt.args, len(names), names[:min(1, len(names))], got.HasMore, tt.count, tt.first, tt.hasMore)
		}
	}
}
