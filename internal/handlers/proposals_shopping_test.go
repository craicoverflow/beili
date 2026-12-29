package handlers

import (
	"context"
	"net/http"
	"regexp"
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
	reviewEmail    = "shopper@example.com"
	reviewPassword = "og-secret-password"
)

func newShoppingReviewFixture(t *testing.T) (*proposalFixture, *ourgroceriestest.Server) {
	t.Helper()
	fake := ourgroceriestest.New()
	t.Cleanup(fake.Close)
	cfg := config.Config{
		BasePath:             "/base",
		OurGroceriesEmail:    reviewEmail,
		OurGroceriesPassword: reviewPassword,
		OurGroceriesListID:   "list-1",
	}
	og := ourgroceries.NewWithBaseURL(fake.URL, reviewEmail, reviewPassword, 5*time.Second)
	f := newProposalFixtureWith(t, cfg, og)
	t.Cleanup(func() {
		if n := len(fake.Inserts()); n != 0 {
			t.Errorf("opening the page sent %d inserts, want none", n)
		}
	})
	return f, fake
}

// planned puts a recipe with these ingredients on the plan.
func (f *proposalFixture) planned(t *testing.T, date, name string, ingredients ...string) {
	t.Helper()
	m := &models.Meal{Name: name, MealTypes: models.MealTypes{models.MealTypeDinner}, Ingredients: ingredients}
	if err := f.meals.Create(context.Background(), m, nil); err != nil {
		t.Fatal(err)
	}
	f.plan(t, models.MealPlanEntry{Date: date, MealType: models.MealTypeDinner, MealID: &m.ID})
}

func (f *proposalFixture) plan(t *testing.T, e models.MealPlanEntry) {
	t.Helper()
	if err := store.NewPlanStore(f.db).SetEntry(context.Background(), &e); err != nil {
		t.Fatal(err)
	}
}

func (f *proposalFixture) proposeShopping(t *testing.T, exclude []string, items ...models.ShoppingProposalItem) *models.Proposal {
	t.Helper()
	return f.add(t, &models.Proposal{Kind: models.ProposalKindShopping}, models.ShoppingProposalPayload{
		StartDate: "2026-03-02", EndDate: "2026-03-08", Exclude: exclude, Items: items,
	}, day(1))
}

func (f *proposalFixture) open(t *testing.T, id string) string {
	t.Helper()
	w := f.do(http.MethodGet, "/proposals/"+id, true)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return w.Body.String()
}

var tickBoxRe = regexp.MustCompile(`<input[^>]*name="item"[^>]*>`)

// tickBoxes maps each tick box's value to whether it starts ticked.
func tickBoxes(body string) map[string]bool {
	out := map[string]bool{}
	for _, tag := range tickBoxRe.FindAllString(body, -1) {
		_, after, _ := strings.Cut(tag, `value="`)
		value, _, _ := strings.Cut(after, `"`)
		out[value] = strings.Contains(tag, " checked")
	}
	return out
}

const planChangedNote = "The plan has changed"

func TestShoppingProposalReviewLines(t *testing.T) {
	f, fake := newShoppingReviewFixture(t)
	f.planned(t, "2026-03-02", "Curry", "5 onions", "2 cloves garlic", "10g garlic", "Salt", "200g rice", "Basil", "1 lemon")
	f.plan(t, models.MealPlanEntry{Date: "2026-03-03", MealType: models.MealTypeDinner, CustomMeal: "Takeaway"})
	fake.SetList(
		ourgroceriestest.Item{Value: "Onions (2)"},
		ourgroceriestest.Item{Value: "Garlic (2 cloves)"},
		ourgroceriestest.Item{Value: "Rice (500g)"},
	)
	p := f.proposeShopping(t, []string{"lemon", "no longer planned"})

	body := f.open(t, p.ID)

	want := map[string]bool{"onion|3": true, "garlic|10g": false, "salt|": true, "basil|": true}
	got := tickBoxes(body)
	if len(got) != len(want) {
		t.Errorf("tick boxes = %v, want %v", got, want)
	}
	for value, ticked := range want {
		if g, ok := got[value]; !ok || g != ticked {
			t.Errorf("tick box %q: present %v, ticked %v; want ticked %v", value, ok, g, ticked)
		}
	}
	wantAll(t, body,
		"2 Mar – 8 Mar", "Curry", "Takeaway", "lemon", "no longer planned",
		"Add 3", "Needed 5", "on the list 2", // top_up
		"check this one", "Needed 2 cloves + 10g", "on the list 2 cloves", // check
		"Rice", "Already on the list", // covered
		`method="post" action="/base/proposals/`+p.ID+`/shopping"`,
		`action="/base/proposals/`+p.ID+`/discard"`,
	)
	if n := strings.Count(body, "check this one"); n != 1 {
		t.Errorf("%d lines say check this one, want 1", n)
	}
}

func TestShoppingProposalReviewNothingToAdd(t *testing.T) {
	f, fake := newShoppingReviewFixture(t)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	fake.SetList(ourgroceriestest.Item{Value: "9 onions"})
	p := f.proposeShopping(t, nil)

	body := f.open(t, p.ID)

	wantAll(t, body, "nothing left to add", "Already on the list", "/discard")
	if strings.Contains(body, "/shopping\"") || len(tickBoxes(body)) != 0 {
		t.Errorf("offers more than discard: %s", body)
	}
}

func TestShoppingProposalReviewPlanChanged(t *testing.T) {
	stored := func(items ...string) []models.ShoppingProposalItem {
		var out []models.ShoppingProposalItem
		for i := 0; i < len(items); i += 2 {
			out = append(out, models.ShoppingProposalItem{Name: items[i], Needed: items[i+1]})
		}
		return out
	}
	tests := map[string]struct {
		items   []models.ShoppingProposalItem
		changed bool
	}{
		"same":                {stored("Onion", "5", "Garlic", "2 cloves + 10g"), false},
		"other order":         {stored("Garlic", "10g + 2 cloves", "onions", "5"), false},
		"amount differs":      {stored("Onions", "4", "Garlic", "2 cloves + 10g"), true},
		"ingredient gone":     {stored("Onions", "5", "Garlic", "2 cloves + 10g", "Salt", ""), true},
		"ingredient added":    {stored("Onions", "5"), true},
		"ingredient replaced": {stored("Onions", "5", "Ginger", "2 cloves + 10g"), true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, fake := newShoppingReviewFixture(t)
			f.planned(t, "2026-03-02", "Curry", "5 onions", "2 cloves garlic", "10g garlic", "1 lemon")
			// The list never matters to the note.
			fake.SetList(ourgroceriestest.Item{Value: "Onions (2)"})
			p := f.proposeShopping(t, []string{"lemon"}, tt.items...)

			body := f.open(t, p.ID)

			if got := strings.Contains(body, planChangedNote); got != tt.changed {
				t.Errorf("note shown = %v, want %v: %s", got, tt.changed, body)
			}
			// The amounts are today's, whatever was stored.
			wantAll(t, body, `value="onion|3"`)
		})
	}
}

func TestShoppingProposalReviewListUnavailable(t *testing.T) {
	fault := ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError}
	tests := map[string]struct {
		setup   func(t *testing.T) *proposalFixture
		message string
	}{
		"unreadable": {func(t *testing.T) *proposalFixture {
			f, fake := newShoppingReviewFixture(t)
			// The client reads once more after a failure.
			fake.FailReads(fault, fault)
			return f
		}, "could not be read"},
		"not configured": {newProposalFixture, "not set up"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := tt.setup(t)
			f.planned(t, "2026-03-02", "Curry", "5 onions")
			p := f.proposeShopping(t, nil)

			body := f.open(t, p.ID)

			wantAll(t, body, tt.message, `href="/base/proposals/`+p.ID+`"`, "Try again", "/discard")
			if strings.Contains(body, "/shopping\"") || len(tickBoxes(body)) != 0 || strings.Contains(body, "nothing left") {
				t.Errorf("offers more than retry and discard: %s", body)
			}
			for _, secret := range []string{reviewEmail, reviewPassword, "127.0.0.1", "getList", "500"} {
				if strings.Contains(body, secret) {
					t.Errorf("page contains %q: %s", secret, body)
				}
			}
		})
	}
}

func TestShoppingProposalReviewEscapesNames(t *testing.T) {
	f, fake := newShoppingReviewFixture(t)
	f.planned(t, "2026-03-02", "Curry <script>meal</script>", "2 <script>item</script>")
	f.plan(t, models.MealPlanEntry{Date: "2026-03-03", MealType: models.MealTypeDinner, CustomMeal: "<script>custom</script>"})
	fake.SetList(ourgroceriestest.Item{Value: "<script>listed</script>"})
	p := f.proposeShopping(t, []string{"<script>excluded</script>"})

	body := f.open(t, p.ID)

	if strings.Contains(body, "<script>") {
		t.Errorf("unescaped name: %s", body)
	}
	wantAll(t, body, "&lt;script&gt;")
}
