package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/models"
)

type planDay struct {
	Date        string           `json:"date"`
	Weekday     string           `json:"weekday"`
	DinnerEmpty bool             `json:"dinner_empty"`
	Entries     []map[string]any `json:"entries"`
}

func (s *testServer) plan(entry models.MealPlanEntry) {
	s.t.Helper()
	if err := s.plans.SetEntry(context.Background(), &entry); err != nil {
		s.t.Fatalf("SetEntry: %v", err)
	}
}

func (s *testServer) mealPlan(args map[string]any) []planDay {
	s.t.Helper()
	res := s.callTool("get_meal_plan", args)
	if res.IsError {
		s.t.Fatalf("get_meal_plan(%v): tool error %+v", args, res.Content)
	}
	var out struct {
		Days []planDay `json:"days"`
	}
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		s.t.Fatal(err)
	}
	return out.Days
}

func day(offset int) string {
	return time.Now().AddDate(0, 0, offset).Format("2006-01-02")
}

func TestGetMealPlan_DefaultWeek(t *testing.T) {
	s := newTestServer(t)
	servings := 6
	curry := s.create(models.Meal{Name: "Curry"})
	s.plan(models.MealPlanEntry{Date: day(0), MealType: models.MealTypeLunch, CustomMeal: "Toast"})
	s.plan(models.MealPlanEntry{Date: day(1), MealType: models.MealTypeDinner, MealID: &curry.ID, Servings: &servings, IsLeftover: true, Notes: "from Sunday"})
	s.plan(models.MealPlanEntry{Date: day(1), MealType: models.MealTypeBreakfast, CustomMeal: "Porridge"})
	s.plan(models.MealPlanEntry{Date: day(7), MealType: models.MealTypeDinner, CustomMeal: "Too late"})
	s.plan(models.MealPlanEntry{Date: day(-1), MealType: models.MealTypeDinner, CustomMeal: "Too early"})

	days := s.mealPlan(map[string]any{})
	if len(days) != 7 {
		t.Fatalf("days: got %d, want 7", len(days))
	}
	for i, d := range days {
		date := time.Now().AddDate(0, 0, i)
		if d.Date != day(i) || d.Weekday != date.Weekday().String() {
			t.Errorf("day %d: got %s %s", i, d.Date, d.Weekday)
		}
		if d.Entries == nil {
			t.Errorf("day %d: entries is null", i)
		}
		if i != 1 && !d.DinnerEmpty {
			t.Errorf("day %d: dinner_empty is false", i)
		}
	}

	wantJSON(t, days[0].Entries, `[{"meal_type":"lunch","recipe_id":null,"name":"Toast","servings":null,"leftover":false,"notes":""}]`)
	if days[1].DinnerEmpty {
		t.Error("leftover dinner: dinner_empty is true")
	}
	wantJSON(t, days[1].Entries, `[
		{"meal_type":"breakfast","recipe_id":null,"name":"Porridge","servings":null,"leftover":false,"notes":""},
		{"meal_type":"dinner","recipe_id":"`+curry.ID+`","name":"Curry","servings":6,"leftover":true,"notes":"from Sunday"}]`)
	if len(days[6].Entries) != 0 {
		t.Errorf("last day: got %v, want no entries", days[6].Entries)
	}
}

func TestGetMealPlan_Ranges(t *testing.T) {
	s := newTestServer(t)
	for _, tt := range []struct {
		args        map[string]any
		first, last string
		count       int
	}{
		{map[string]any{"start_date": "2026-03-27"}, "2026-03-27", "2026-04-02", 7},
		{map[string]any{"end_date": day(1)}, day(0), day(1), 2},
		{map[string]any{"start_date": "2026-05-05", "end_date": "2026-05-05"}, "2026-05-05", "2026-05-05", 1},
		{map[string]any{"start_date": "2026-01-01", "end_date": "2026-04-02"}, "2026-01-01", "2026-04-02", 92},
	} {
		days := s.mealPlan(tt.args)
		if len(days) != tt.count || days[0].Date != tt.first || days[len(days)-1].Date != tt.last {
			t.Errorf("%v: got %d days, want %d from %s to %s", tt.args, len(days), tt.count, tt.first, tt.last)
		}
	}
}

func TestGetMealPlan_BadRange(t *testing.T) {
	s := newTestServer(t)
	for _, tt := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"start_date": "2026-05-05", "end_date": "2026-05-04"}, "is before start_date"},
		{map[string]any{"start_date": "5 May 2026"}, `start_date "5 May 2026" is not a date; use YYYY-MM-DD`},
		{map[string]any{"end_date": "2026-02-30"}, `end_date "2026-02-30" is not a date; use YYYY-MM-DD`},
		{map[string]any{"start_date": "2026-01-01", "end_date": "2026-04-03"}, "93 days; the most is 92"},
		{map[string]any{"start_date": "0001-01-01", "end_date": "9999-12-31"}, "the most is 92"},
	} {
		res := s.callTool("get_meal_plan", tt.args)
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, tt.want) {
			t.Errorf("%v: got %+v, want tool error containing %q", tt.args, res, tt.want)
		}
	}
}

func TestGetMealPlan_DeletedRecipe(t *testing.T) {
	s := newTestServer(t)
	curry := s.create(models.Meal{Name: "Curry"})
	s.plan(models.MealPlanEntry{Date: day(0), MealType: models.MealTypeDinner, MealID: &curry.ID})
	if err := s.meals.Delete(context.Background(), curry.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	today := s.mealPlan(map[string]any{})[0]
	if len(today.Entries) != 0 || !today.DinnerEmpty {
		t.Errorf("got %+v, want an empty dinner and no entries", today)
	}
}

func wantJSON(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	g, _ := json.Marshal(got)
	wb, _ := json.Marshal(w)
	if string(g) != string(wb) {
		t.Errorf("got %s, want %s", g, wb)
	}
}
