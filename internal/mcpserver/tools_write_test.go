package mcpserver_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

// importArgs is a minimal valid propose_import call with extra overriding it.
func importArgs(extra object) object {
	args := object{
		"name": "Zanzibar Pilau", "servings": 6,
		"ingredients":  []object{{"qty": 240, "unit": "g", "name": "cherry tomatoes", "prep": "halved"}},
		"instructions": []string{"Cook at 180C"},
	}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

// imported calls propose_import expecting success and returns the proposal.
func (s *testServer) imported(args object) (*models.Proposal, *models.ImportProposalPayload) {
	s.t.Helper()
	res := s.callTool("propose_import", args)
	if res.IsError {
		s.t.Fatalf("propose_import(%v): tool error %+v", args, res.Content)
	}
	var out struct{ ID, Message string }
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		s.t.Fatal(err)
	}
	p, err := s.proposals.GetByID(context.Background(), out.ID)
	if err != nil {
		s.t.Fatal(err)
	}
	payload, err := p.ImportPayload()
	if err != nil {
		s.t.Fatal(err)
	}
	return p, payload
}

func (s *testServer) importRejected(args object, want string) {
	s.t.Helper()
	before := len(s.pending())
	res := s.callTool("propose_import", args)
	if !res.IsError {
		s.t.Errorf("propose_import(%v): want a tool error", args)
	} else if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, want) {
		s.t.Errorf("propose_import(%v): got %+v, want it to mention %q", args, res.Content, want)
	}
	if after := len(s.pending()); after != before {
		s.t.Errorf("propose_import(%v): stored a proposal", args)
	}
}

func TestProposeImport_StoresProposalOnly(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	p, got := s.imported(importArgs(object{
		"name": "  Zanzibar Pilau ", "description": "Spiced", "meal_types": []string{"dinner"}, "cuisine": "Swahili",
		"prep_time": 0, "cook_time": 40, "notes": "From a friend", "image_url": "https://example.com/p.jpg",
		"ingredients": []object{
			{"qty": 240, "unit": "g", "name": "cherry tomatoes", "prep": "halved"},
			{"qty": 2, "unit": "tbsp", "name": "olive oil"},
		},
		"instructions": []string{" Cook at 180C ", " "},
		"sources":      []object{{"type": "url", "url": " https://example.com/pilau ", "title": "Pilau"}},
	}))

	six, zero, forty := 6, 0, 40
	want := &models.ImportProposalPayload{
		Name: "Zanzibar Pilau", Description: "Spiced", Category: models.CategoryMain,
		MealTypes: models.MealTypes{models.MealTypeDinner}, Cuisine: "Swahili",
		PrepTime: &zero, CookTime: &forty, Servings: &six,
		Ingredients:  []string{"240 g cherry tomatoes, halved", "30 ml olive oil"},
		Instructions: []string{"Cook at 180C"},
		ImageURL:     "https://example.com/p.jpg", Notes: "From a friend",
		Sources: models.ProposalSources{{Type: models.SourceTypeURL, Title: "Pilau", URL: "https://example.com/pilau"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %+v, want %+v", got, want)
	}
	if p.Kind != models.ProposalKindImport || p.MealID != nil || p.BaseUpdatedAt != nil || p.Summary != "" {
		t.Errorf("proposal = %+v", p)
	}

	for _, f := range []store.ListFilters{{Category: "all"}, {Category: "all", Query: "Zanzibar"}} {
		if meals, err := s.meals.List(ctx, f); err != nil || len(meals) != 0 {
			t.Errorf("List(%+v) = %d meals, %v", f, len(meals), err)
		}
	}
	if _, err := s.meals.Random(ctx, store.ListFilters{Category: "all"}); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("Random: %v", err)
	}
	if n := len(s.list(nil).Recipes); n != 0 {
		t.Errorf("list_recipes = %d", n)
	}
}

func TestProposeImport_SourcesAreOptional(t *testing.T) {
	s := newTestServer(t)
	_, got := s.imported(importArgs(nil))
	if len(got.Sources) != 0 {
		t.Errorf("sources = %+v", got.Sources)
	}
	_, got = s.imported(importArgs(object{"sources": []object{{"type": "book", "title": "Jerusalem", "page_reference": "p. 47"}}}))
	if len(got.Sources) != 1 || got.Sources[0].PageReference != "p. 47" || got.Sources[0].URL != "" {
		t.Errorf("sources = %+v", got.Sources)
	}
}

func TestProposeImport_Rejections(t *testing.T) {
	s := newTestServer(t)
	ing := func(item object) object { return object{"ingredients": []object{item}} }
	src := func(source object) object { return object{"sources": []object{source}} }

	tests := []struct {
		args object
		want string
	}{
		{object{"name": " "}, "name"},
		{object{"name": strings.Repeat("a", 201)}, "200"},
		{object{"servings": 0}, "servings"},
		{object{"servings": nil}, "servings"},
		{object{"ingredients": []object{}}, "ingredients"},
		{object{"instructions": []string{}}, "instructions"},
		{object{"instructions": []string{" ", ""}}, "instructions"},
		{object{"category": "dessert"}, "category"},
		{object{"meal_types": []string{"brunch"}}, "brunch"},
		{object{"prep_time": -1}, "prep_time"},
		{object{"cook_time": -1}, "cook_time"},
		{src(object{"type": "podcast", "title": "x"}), "podcast"},
		{src(object{"type": "book", "title": " ", "notes": "n"}), "title"},
		{ing(object{"qty": 1, "unit": "cup", "name": "milk"}), "cup"},
		{ing(object{"qty": 8, "unit": "oz", "name": "butter"}), "oz"},
		{ing(object{"qty": 1, "name": "onion", "prep": "in 8 wedges"}), "prep"},
		{ing(object{"name": "2 eggs"}), "2 eggs"},
		{ing(object{"keep": "1 egg", "name": "egg"}), "keep"},
	}
	for _, bad := range []string{
		"javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "ftp://example.com/x",
		"/relative/path", "example.com/recipe", "https://", "http://:80/x", "https:example.com",
	} {
		for _, args := range []object{{"image_url": bad}, src(object{"type": "url", "title": "t", "url": bad})} {
			tests = append(tests, struct {
				args object
				want string
			}{args, "http"})
		}
	}
	for _, tt := range tests {
		s.importRejected(importArgs(tt.args), tt.want)
	}

	missing := importArgs(nil)
	delete(missing, "servings")
	s.importRejected(missing, "servings")
}

func TestProposeImport_DuplicateSource(t *testing.T) {
	s := newTestServer(t)
	meal := s.curry()
	s.importRejected(importArgs(object{"sources": []object{
		{"type": "url", "url": "https://example.com/new"},
		{"type": "url", "url": "https://example.com/curry"},
	}}), meal.ID)
}

func TestProposeImport_Cap(t *testing.T) {
	s := newTestServer(t)
	for range store.MaxPendingProposals {
		s.imported(importArgs(nil))
	}
	s.importRejected(importArgs(nil), "Pending")
}

func TestProposeImport_ReviewLink(t *testing.T) {
	for publicURL, want := range map[string]string{
		"https://beili.example.com/": "https://beili.example.com/proposals/%s",
		"":                           "Open Pending in Béilí",
	} {
		s := newTestServerWith(t, config.Config{MCPToken: testToken, PublicURL: publicURL})
		res := s.callTool("propose_import", importArgs(nil))
		var out struct{ ID, Message string }
		if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
			t.Fatal(err)
		}
		if w := strings.ReplaceAll(want, "%s", out.ID); out.ID == "" || !strings.Contains(out.Message, w) {
			t.Errorf("PublicURL %q: id %q, message %q; want %q", publicURL, out.ID, out.Message, w)
		}
	}
}
