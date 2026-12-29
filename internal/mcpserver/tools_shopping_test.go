package mcpserver_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/ourgroceries/ourgroceriestest"
	"github.com/craicoverflow/beili/internal/store"
)

const (
	ogEmail    = "shopper@example.com"
	ogPassword = "og-secret-password"
)

func shoppingConfig() config.Config {
	return config.Config{
		MCPToken:             testToken,
		ShoppingList:         true,
		OurGroceriesEmail:    ogEmail,
		OurGroceriesPassword: ogPassword,
		OurGroceriesListID:   "list-1",
	}
}

// newShoppingServer is a test server whose OurGroceries list is a fake.
func newShoppingServer(t *testing.T) (*testServer, *ourgroceriestest.Server) {
	t.Helper()
	fake := ourgroceriestest.New()
	t.Cleanup(fake.Close)
	og := ourgroceries.NewWithBaseURL(fake.URL, ogEmail, ogPassword, 5*time.Second)
	return newTestServerWithList(t, shoppingConfig(), og), fake
}

type preview struct {
	Items []map[string]any `json:"items"`
	// Meals is nil if the field is missing or null.
	Meals       []string `json:"meals_without_ingredients"`
	ListChecked bool     `json:"list_checked"`
	Message     string   `json:"message"`
}

func (s *testServer) preview(args map[string]any) preview {
	s.t.Helper()
	res := s.callTool("preview_shopping_list", args)
	if res.IsError {
		s.t.Fatalf("preview_shopping_list(%v): tool error %+v", args, res.Content)
	}
	var out preview
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *testServer) planCurry(date string) {
	s.t.Helper()
	curry := s.create(models.Meal{Name: "Curry", Ingredients: []string{"5 onions", "2 cloves garlic", "10g garlic", "Salt"}})
	s.plan(models.MealPlanEntry{Date: date, MealType: models.MealTypeDinner, MealID: &curry.ID})
}

func item(name, needed, onList, toAdd, status string) map[string]any {
	m := map[string]any{"name": name, "needed": needed, "on_list": onList, "to_add": toAdd, "meals": []any{"Curry"}}
	if status != "" {
		m["status"] = status
	}
	return m
}

func TestPreviewShoppingList(t *testing.T) {
	s, fake := newShoppingServer(t)
	s.planCurry(day(0))
	s.plan(models.MealPlanEntry{Date: day(1), MealType: models.MealTypeDinner, CustomMeal: "Takeaway"})
	fake.SetList(
		ourgroceriestest.Item{Value: "Onions (2)"},
		ourgroceriestest.Item{Value: "Garlic (2 cloves)"},
		ourgroceriestest.Item{Value: "Salt", CrossedOff: true},
	)

	got := s.preview(map[string]any{})
	want := preview{
		Items: []map[string]any{
			item("Onions", "5", "2", "3", "top_up"),
			item("Garlic", "2 cloves + 10g", "2 cloves", "10g", "check"),
			item("Salt", "", "", "", "add"),
		},
		Meals:       []string{"Takeaway"},
		ListChecked: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if n := len(fake.Inserts()); n != 0 {
		t.Errorf("a preview sent %d inserts, want none", n)
	}
}

func TestPreviewShoppingListCovered(t *testing.T) {
	s, fake := newShoppingServer(t)
	s.planCurry(day(0))
	fake.SetList(ourgroceriestest.Item{Value: "8 onions"})

	got := s.preview(map[string]any{}).Items[0]
	if want := item("Onions", "5", "8", "", "covered"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPreviewShoppingListUnreadable(t *testing.T) {
	failing := func(kind ourgroceriestest.Failure) func(t *testing.T) *testServer {
		return func(t *testing.T) *testServer {
			s, fake := newShoppingServer(t)
			// The client reads once more after a failure.
			fake.FailReads(ourgroceriestest.Fault{Kind: kind}, ourgroceriestest.Fault{Kind: kind})
			return s
		}
	}
	tests := map[string]struct {
		server  func(t *testing.T) *testServer
		logs    bool
		message string
	}{
		"server error": {failing(ourgroceriestest.ServerError), true, "could not be read"},
		"unauthorised": {failing(ourgroceriestest.Unauthorized), true, "could not be read"},
		"no client": {func(t *testing.T) *testServer {
			return newTestServerWith(t, shoppingConfig())
		}, false, "not set up"},
		"not configured": {func(t *testing.T) *testServer {
			og := ourgroceries.NewWithBaseURL("http://127.0.0.1:1", ogEmail, ogPassword, time.Second)
			return newTestServerWithList(t, config.Config{MCPToken: testToken, ShoppingList: true}, og)
		}, false, "not set up"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			logs := captureSlog(t)
			s := tt.server(t)
			s.planCurry(day(0))

			res := s.callTool("preview_shopping_list", map[string]any{})
			var got preview
			if err := json.Unmarshal(res.StructuredContent, &got); err != nil {
				t.Fatalf("decode %+v: %v", res, err)
			}

			if got.ListChecked || !strings.Contains(got.Message, tt.message) {
				t.Errorf("list_checked %v, message %q; want false and %q", got.ListChecked, got.Message, tt.message)
			}
			want := []map[string]any{
				item("Onions", "5", "", "", ""),
				item("Garlic", "2 cloves + 10g", "", "", ""),
				item("Salt", "", "", "", ""),
			}
			if !reflect.DeepEqual(got.Items, want) {
				t.Errorf("items: got %v\nwant %v", got.Items, want)
			}
			text := string(res.StructuredContent)
			for _, c := range res.Content {
				text += c.Text
			}
			for _, secret := range []string{ogEmail, ogPassword, "http", "127.0.0.1", "getList", "401", "500"} {
				if strings.Contains(text, secret) {
					t.Errorf("result contains %q: %s", secret, text)
				}
			}
			if logged := strings.Contains(logs.String(), "mcp preview_shopping_list"); logged != tt.logs {
				t.Errorf("error logged: %v, want %v; logs %s", logged, tt.logs, logs)
			}
			if strings.Contains(logs.String(), ogPassword) {
				t.Errorf("password logged: %s", logs)
			}
		})
	}
}

func TestPreviewShoppingListRange(t *testing.T) {
	s, _ := newShoppingServer(t)
	for date, name := range map[string]string{day(-30): "Long ago", day(0): "Today", day(6): "Day six", day(7): "Day seven"} {
		s.plan(models.MealPlanEntry{Date: date, MealType: models.MealTypeDinner, CustomMeal: name})
	}

	tests := []struct {
		args map[string]any
		want []string
	}{
		{map[string]any{}, []string{"Today", "Day six"}},
		// 31 days, mostly passed: the range is used as given.
		{map[string]any{"start_date": day(-30), "end_date": day(0)}, []string{"Long ago", "Today"}},
		{map[string]any{"start_date": day(100)}, []string{}},
	}
	for _, tt := range tests {
		got := s.preview(tt.args)
		if got.Items == nil || len(got.Items) != 0 {
			t.Errorf("%v: items %v, want []", tt.args, got.Items)
		}
		if !reflect.DeepEqual(got.Meals, tt.want) {
			t.Errorf("%v: meals %#v, want %#v", tt.args, got.Meals, tt.want)
		}
	}

	for _, args := range []map[string]any{
		{"start_date": day(0), "end_date": day(31)}, // 32 days
		{"start_date": day(1), "end_date": day(0)},
		{"start_date": "tomorrow"},
	} {
		if res := s.callTool("preview_shopping_list", args); !res.IsError {
			t.Errorf("%v: no tool error: %s", args, res.StructuredContent)
		}
	}
}

func TestPreviewShoppingListAbsentWhenFeatureOff(t *testing.T) {
	var got struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	newTestServer(t).rpc("tools/list", map[string]any{}, &got)
	if len(got.Tools) == 0 {
		t.Fatal("no tools listed")
	}
	for _, tool := range got.Tools {
		if tool.Name == "preview_shopping_list" || tool.Name == "propose_shopping_items" {
			t.Errorf("%s is listed with the shopping list feature off", tool.Name)
		}
	}
}

const proposeShopping = "propose_shopping_items"

func TestProposeShoppingItems(t *testing.T) {
	s, fake := newShoppingServer(t)
	s.planCurry(day(0))
	onList := []ourgroceriestest.Item{{Value: "Onions (2)"}}
	fake.SetList(onList...)

	res := s.callTool(proposeShopping, map[string]any{"exclude": []string{"salt"}})
	if res.IsError {
		t.Fatalf("tool error: %+v", res.Content)
	}
	var out struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(res.StructuredContent, &out); err != nil {
		t.Fatal(err)
	}
	pending := s.pending()
	if len(pending) != 1 || pending[0].ID != out.ID || pending[0].Kind != models.ProposalKindShopping {
		t.Fatalf("pending = %+v, id %q", pending, out.ID)
	}
	if !strings.Contains(out.Message, "Pending") {
		t.Errorf("message %q does not say where to review", out.Message)
	}
	got, err := pending[0].ShoppingPayload()
	if err != nil {
		t.Fatal(err)
	}
	want := &models.ShoppingProposalPayload{
		StartDate: day(0),
		EndDate:   day(6),
		Exclude:   []string{"salt"},
		Items: []models.ShoppingProposalItem{
			{Name: "Onions", Needed: "5"},
			{Name: "Garlic", Needed: "2 cloves + 10g"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("payload = %+v, want %+v", got, want)
	}
	if n := len(fake.Inserts()); n != 0 {
		t.Errorf("sent %d inserts, want none", n)
	}
	if !reflect.DeepEqual(fake.List(), onList) {
		t.Errorf("list changed: %+v", fake.List())
	}
}

func TestProposeShoppingItemsReviewLink(t *testing.T) {
	fake := ourgroceriestest.New()
	t.Cleanup(fake.Close)
	cfg := shoppingConfig()
	cfg.PublicURL = "https://beili.example.com"
	s := newTestServerWithList(t, cfg, ourgroceries.NewWithBaseURL(fake.URL, ogEmail, ogPassword, 5*time.Second))
	s.planCurry(day(0))

	res := s.callTool(proposeShopping, map[string]any{})
	pending := s.pending()
	if res.IsError || len(pending) != 1 {
		t.Fatalf("result %+v, pending %+v", res, pending)
	}
	if want := "https://beili.example.com/proposals/" + pending[0].ID; !strings.Contains(string(res.StructuredContent), want) {
		t.Errorf("no review link %q: %s", want, res.StructuredContent)
	}
}

func TestProposeShoppingItemsRefused(t *testing.T) {
	plain := func(args map[string]any, list ...ourgroceriestest.Item) func(t *testing.T) (*testServer, map[string]any) {
		return func(t *testing.T) (*testServer, map[string]any) {
			s, fake := newShoppingServer(t)
			s.planCurry(day(0))
			fake.SetList(list...)
			t.Cleanup(func() {
				if n := len(fake.Inserts()); n != 0 {
					t.Errorf("sent %d inserts, want none", n)
				}
			})
			return s, args
		}
	}
	tests := map[string]struct {
		setup func(t *testing.T) (*testServer, map[string]any)
		want  []string
		logs  bool
	}{
		"unknown exclude": {
			setup: plain(map[string]any{"exclude": []string{"salt", "Milk", "Bread"}}),
			want:  []string{`"Milk"`, `"Bread"`},
		},
		"32 days": {
			setup: plain(map[string]any{"start_date": day(0), "end_date": day(31)}),
			want:  []string{"31"},
		},
		"all excluded": {
			setup: plain(map[string]any{"exclude": []string{"onion", "garlic", "salt"}}),
			want:  []string{"nothing to add"},
		},
		"all covered": {
			setup: plain(map[string]any{},
				ourgroceriestest.Item{Value: "9 onions"},
				ourgroceriestest.Item{Value: "Garlic (9 cloves + 90g)"},
				ourgroceriestest.Item{Value: "Salt"}),
			want: []string{"nothing to add"},
		},
		"unreadable list": {
			setup: func(t *testing.T) (*testServer, map[string]any) {
				s, fake := newShoppingServer(t)
				s.planCurry(day(0))
				// The client reads once more after a failure.
				fault := ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError}
				fake.FailReads(fault, fault)
				return s, map[string]any{}
			},
			want: []string{"could not be read"},
			logs: true,
		},
		"not configured": {
			setup: func(t *testing.T) (*testServer, map[string]any) {
				s := newTestServerWith(t, config.Config{MCPToken: testToken, ShoppingList: true})
				s.planCurry(day(0))
				return s, map[string]any{}
			},
			want: []string{"not set up"},
		},
		"too many pending": {
			setup: func(t *testing.T) (*testServer, map[string]any) {
				s, args := plain(map[string]any{})(t)
				for range store.MaxPendingProposals {
					p := &models.Proposal{Kind: models.ProposalKindImport, Payload: `{}`}
					if err := s.proposals.Create(context.Background(), p); err != nil {
						t.Fatal(err)
					}
				}
				return s, args
			},
			want: []string{"already waiting"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			logs := captureSlog(t)
			s, args := tt.setup(t)
			before := len(s.pending())

			res := s.callTool(proposeShopping, args)
			if !res.IsError {
				t.Fatalf("no tool error: %s", res.StructuredContent)
			}
			text := string(res.StructuredContent)
			for _, c := range res.Content {
				text += c.Text
			}
			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("error %q lacks %q", text, want)
				}
			}
			for _, secret := range []string{ogEmail, ogPassword, "http", "127.0.0.1", "getList", "500"} {
				if strings.Contains(text, secret) {
					t.Errorf("result contains %q: %s", secret, text)
				}
			}
			if after := len(s.pending()); after != before {
				t.Errorf("pending went from %d to %d", before, after)
			}
			if logged := strings.Contains(logs.String(), "mcp propose_shopping_items"); logged != tt.logs {
				t.Errorf("error logged: %v, want %v; logs %s", logged, tt.logs, logs)
			}
			if strings.Contains(logs.String(), ogPassword) {
				t.Errorf("password logged: %s", logs)
			}
		})
	}
}
