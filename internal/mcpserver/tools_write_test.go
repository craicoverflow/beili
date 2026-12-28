package mcpserver_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
)

type object = map[string]any

func (s *testServer) recipe(id string) *models.Meal {
	s.t.Helper()
	m, err := s.meals.GetByID(context.Background(), id, "")
	if err != nil {
		s.t.Fatal(err)
	}
	return m
}

// curry saves a recipe with every editable field set.
func (s *testServer) curry() *models.Meal {
	s.t.Helper()
	ten, thirty, two := 10, 30, 2
	m := s.create(models.Meal{
		Name: "Curry", Description: "mild", Cuisine: "Indian", Notes: "good",
		MealTypes: models.MealTypes{models.MealTypeDinner},
		PrepTime:  &ten, CookTime: &thirty, Servings: &two,
		Ingredients:  models.StringList{"1 onion, cut into 8 wedges", "500 g chicken"},
		Instructions: models.StringList{"Chop", "Cook"},
	}, models.Source{Type: models.SourceTypeURL, URL: "https://example.com/curry"})
	return s.recipe(m.ID)
}

func (s *testServer) pending() []models.Proposal {
	s.t.Helper()
	list, err := s.proposals.List(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	return list
}

// propose calls propose_edit for the recipe, adding a summary unless the
// caller gives one.
func (s *testServer) propose(id string, args object) toolResult {
	s.t.Helper()
	all := object{"id": id, "summary": "change it"}
	for k, v := range args {
		all[k] = v
	}
	return s.callTool("propose_edit", all)
}

// proposed calls propose_edit expecting success and returns the stored payload.
func (s *testServer) proposed(id string, args object) *models.EditProposalPayload {
	s.t.Helper()
	res := s.propose(id, args)
	if res.IsError {
		s.t.Fatalf("propose_edit(%v): tool error %+v", args, res.Content)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		s.t.Fatal(err)
	}
	p, err := s.proposals.GetByID(context.Background(), out.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	payload, err := p.EditPayload()
	if err != nil {
		s.t.Fatal(err)
	}
	return payload
}

func (s *testServer) rejected(id string, args object, want string) {
	s.t.Helper()
	before := len(s.pending())
	res := s.propose(id, args)
	if !res.IsError {
		s.t.Errorf("propose_edit(%v): want a tool error", args)
	} else if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, want) {
		s.t.Errorf("propose_edit(%v): got %+v, want it to mention %q", args, res.Content, want)
	}
	if after := len(s.pending()); after != before {
		s.t.Errorf("propose_edit(%v): stored a proposal", args)
	}
}

func TestProposeEdit_StoresProposalOnly(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()

	s.proposed(meal.ID, object{"name": "  Hot curry  ", "summary": "  hotter  "})

	if got := s.recipe(meal.ID); !reflect.DeepEqual(got, meal) {
		t.Errorf("recipe changed:\n got %+v\nwant %+v", got, meal)
	}
	all, err := s.meals.List(context.Background(), store.ListFilters{Category: "all"})
	if err != nil || len(all) != 1 {
		t.Errorf("meals = %d, %v; want 1", len(all), err)
	}
	list := s.pending()
	if len(list) != 1 {
		t.Fatalf("pending = %d, want 1", len(list))
	}
	p := list[0]
	if p.Kind != models.ProposalKindEdit || p.MealID == nil || *p.MealID != meal.ID || p.Summary != "hotter" {
		t.Errorf("proposal = %+v", p)
	}
	if p.BaseUpdatedAt == nil || !p.BaseUpdatedAt.Equal(meal.UpdatedAt) {
		t.Errorf("BaseUpdatedAt = %v, want %v", p.BaseUpdatedAt, meal.UpdatedAt)
	}
	if p.Payload != `{"name":"Hot curry"}` {
		t.Errorf("payload = %s", p.Payload)
	}
}

func TestProposeEdit_KeepClearAndIngredients(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()

	got := s.proposed(meal.ID, object{
		"clear": []string{"prep_time"},
		"ingredients": []object{
			{"keep": "1 onion, cut into 8 wedges"},
			{"qty": 2, "unit": "tbsp", "name": "olive oil"},
			{"name": "salt", "prep": "to taste"},
		},
	})
	want := &models.EditProposalPayload{
		Ingredients: &models.StringList{"1 onion, cut into 8 wedges", "30 ml olive oil", "Salt, to taste"},
		Clear:       []string{"prep_time"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %+v, want %+v", got, want)
	}
}

// Emptying a field must survive storage rather than read back as omitted.
func TestProposeEdit_Emptying(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()

	got := s.proposed(meal.ID, object{
		"description": "", "cuisine": " ", "notes": "",
		"meal_types": []string{}, "instructions": []string{" ", ""},
	})
	empty := ""
	want := &models.EditProposalPayload{
		Description: &empty, Cuisine: &empty, Notes: &empty,
		MealTypes: &models.MealTypes{}, Instructions: &models.StringList{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %+v, want %+v", got, want)
	}
}

func TestProposeEdit_AllFields(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()

	got := s.proposed(meal.ID, object{
		"category": "toddler", "meal_types": []string{"lunch", "side"}, "prep_time": 0, "cook_time": 45,
		"servings": 1, "instructions": []string{" Heat to 180C ", ""},
	})
	if *got.Category != models.CategoryToddler || !slices.Equal(*got.MealTypes, models.MealTypes{"lunch", "side"}) ||
		*got.PrepTime != 0 || *got.CookTime != 45 || *got.Servings != 1 ||
		!slices.Equal(*got.Instructions, models.StringList{"Heat to 180C"}) {
		t.Errorf("payload = %+v", got)
	}
}

func TestProposeEdit_Rejections(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()
	ing := func(items ...object) object { return object{"ingredients": items} }
	name := object{"name": "New"}
	with := func(extra object) object { extra["name"] = "New"; return extra }

	tests := []struct {
		args object
		want string
	}{
		{with(object{"summary": ""}), "summary"},
		{with(object{"summary": "  "}), "summary"},
		{with(object{"summary": "one\ntwo"}), "summary"},
		{object{"name": " "}, "name"},
		{object{"name": strings.Repeat("a", 201)}, "200"},
		{object{"category": "dessert"}, "category"},
		{object{"category": ""}, "category"},
		{object{"meal_types": []string{"dinner", "brunch"}}, "brunch"},
		{object{"prep_time": -1}, "prep_time"},
		{object{"cook_time": -1}, "cook_time"},
		{object{"servings": 0}, "servings"},
		{with(object{"clear": []string{"notes"}}), "notes"},
		{object{"clear": []string{"servings"}, "servings": 4}, "servings"},
		{object{"clear": []string{"cook_time"}, "cook_time": 4}, "cook_time"},
		{object{"ingredients": []object{}}, "empty"},
		{ing(object{"keep": "1 onion"}), "1 onion"},
		{ing(object{"keep": "500 g Chicken"}), "500 g Chicken"},
		{ing(object{"keep": "500 g chicken", "qty": 1}), "keep"},
		{ing(object{"keep": "500 g chicken", "name": ""}), "keep"},
		{ing(object{}), "name"},
		{ing(object{"qty": 1, "unit": "cup", "name": "milk"}), "cup"},
		{ing(object{"qty": 1, "unit": "oz", "name": "milk"}), "oz"},
		{ing(object{"qty": 1, "unit": "lb", "name": "mince"}), "lb"},
		{ing(object{"qty": 1, "unit": "pint", "name": "milk"}), "pint"},
		{ing(object{"qty": 1, "unit": "slug", "name": "milk"}), "slug"},
		{ing(object{"qty": 1, "name": "onion", "prep": "in 8 wedges"}), "prep"},
		{ing(object{"name": " "}), "name"},
		{ing(object{"name": "2 eggs"}), "2 eggs"},
		{ing(object{"qty": -1, "unit": "g", "name": "flour"}), "negative"},
		{ing(object{"unit": "g", "name": "flour"}), "no quantity"},
		{ing(object{"qty": 0.05, "unit": "g", "name": "saffron"}), "0.1"},
		// Fields that are not editable are refused by the schema.
		{with(object{"image_url": "https://example.com/x.jpg"}), "image_url"},
		{with(object{"sources": []object{}}), "sources"},
		// Nothing would change.
		{object{}, "change"},
		{object{"name": " Curry ", "description": "mild", "category": "main", "meal_types": []string{"dinner"}, "prep_time": 10, "servings": 2}, "change"},
		{ing(object{"keep": "1 onion, cut into 8 wedges"}, object{"qty": 500, "unit": "g", "name": "chicken"}), "change"},
		{object{"instructions": []string{"Chop", "Cook", " "}}, "change"},
	}
	for _, tt := range tests {
		s.rejected(meal.ID, tt.args, tt.want)
	}

	s.rejected("nope", name, "no recipe")

	// Order is part of the recipe, so reordering is a change.
	s.proposed(meal.ID, object{"instructions": []string{"Cook", "Chop"}})
}

func TestProposeEdit_SupersededRecipe(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()
	if err := s.meals.CreateFork(context.Background(), meal.ID, &models.Meal{Name: "Curry v2"}, nil); err != nil {
		t.Fatal(err)
	}
	s.proposed(meal.ID, object{"name": "Old curry"})
}

func TestProposeEdit_Cap(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()
	for range store.MaxPendingProposals {
		p := &models.Proposal{Kind: models.ProposalKindImport, Payload: `{}`}
		if err := s.proposals.Create(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	s.rejected(meal.ID, object{"name": "New"}, "Pending")
}

func TestProposeEdit_ReviewLink(t *testing.T) {
	tests := []struct{ publicURL, want string }{
		{"https://beili.example.com", "https://beili.example.com/proposals/%s"},
		{"https://example.com/beili/", "https://example.com/beili/proposals/%s"},
		{"", "Open Pending in Béilí"},
	}
	for _, tt := range tests {
		s := newTestServerWith(t, config.Config{MCPToken: testToken, PublicURL: tt.publicURL})
		res := s.propose(s.curry().ID, object{"name": "New"})
		if res.IsError {
			t.Fatalf("tool error: %+v", res.Content)
		}
		var out struct{ ID, Message string }
		if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
			t.Fatal(err)
		}
		want := strings.ReplaceAll(tt.want, "%s", out.ID)
		if out.ID == "" || !strings.Contains(out.Message, want) {
			t.Errorf("PublicURL %q: got id %q, message %q; want %q", tt.publicURL, out.ID, out.Message, want)
		}
		if tt.publicURL == "" && strings.Contains(out.Message, "/proposals/") {
			t.Errorf("guessed a link: %q", out.Message)
		}
	}
}
