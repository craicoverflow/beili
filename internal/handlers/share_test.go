package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/craicoverflow/beili/internal/config"
	appdb "github.com/craicoverflow/beili/internal/db"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/scraper"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/static"
)

const pieLink = "https://www.bbcgoodfood.com/recipes/pie"

type stubScraper struct {
	data *scraper.RecipeData
	err  error
}

func (s stubScraper) Scrape(ctx context.Context, _ string) (*scraper.RecipeData, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.err != nil {
		return nil, s.err
	}
	data := *s.data
	return &data, nil
}

func newShareFixture(t *testing.T, s scraper.Scraper) (*ShareHandler, *store.MealStore) {
	t.Helper()
	db, err := appdb.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	meals := store.NewMealStore(db)
	cfg := config.Config{BasePath: "/b"}
	return NewShareHandler(&ScrapeHandler{scraper: s, cfg: cfg}, meals, cfg), meals
}

func pie() stubScraper {
	servings := 4
	return stubScraper{data: &scraper.RecipeData{
		Name: "Pie <script>", Ingredients: []string{"1 onion"}, Instructions: []string{"Bake."},
		ImageURL: "https://example.com/pie.jpg", Servings: &servings, Cuisine: "British",
		MealTypes: []models.MealType{models.MealTypeDinner},
	}}
}

func postShare(h *ShareHandler, link string, htmx bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/share", strings.NewReader(url.Values{"url": {link}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if htmx {
		r.Header.Set("HX-Request", "true")
	}
	w := httptest.NewRecorder()
	h.HandleImport(w, r)
	return w
}

func allMeals(t *testing.T, s *store.MealStore) []models.Meal {
	t.Helper()
	list, err := s.List(context.Background(), store.ListFilters{})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestSharedLink(t *testing.T) {
	tests := []struct{ name, query, want string }{
		{"android puts it in text", "text=" + url.QueryEscape(pieLink), pieLink},
		{"text with a title", "text=" + url.QueryEscape("Best pie ever! "+pieLink+"\nSent from my phone"), pieLink},
		{"empty url falls back to text", "url=&text=" + url.QueryEscape(pieLink), pieLink},
		{"encoded url", "url=" + url.QueryEscape(pieLink+"?a=1&b=2"), pieLink + "?a=1&b=2"},
		{"shortcut does not encode", "url=" + pieLink + "?a=1&b=2", pieLink + "?a=1&b=2"},
		{"tracking removed", "url=" + url.QueryEscape(pieLink+"?utm_source=x&fbclid=y&page=2#method"), pieLink + "?page=2"},
		{"full stop after the link", "text=" + url.QueryEscape("See "+pieLink+"."), pieLink},
		{"no link", "text=hello", ""},
		{"not a web link", "url=" + url.QueryEscape("javascript:alert(1)"), ""},
		{"file", "url=file:///etc/passwd", ""},
		{"nothing", "", ""},
	}
	for _, tt := range tests {
		if got := sharedLink(&url.URL{Path: "/share", RawQuery: tt.query}); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Only a page opened by the phone itself may import without a tap.
func TestHandleShare_StartsByItselfUnlessOpenedByAnotherSite(t *testing.T) {
	h, _ := newShareFixture(t, pie())
	for site, auto := range map[string]bool{"none": true, "same-origin": true, "same-site": true, "cross-site": false, "": false} {
		r := httptest.NewRequest(http.MethodGet, "/share?url="+url.QueryEscape(pieLink), nil)
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		h.HandleShare(w, r)
		body := w.Body.String()
		if got := strings.Contains(body, `hx-trigger="load, submit"`); got != auto {
			t.Errorf("Sec-Fetch-Site %q: starts by itself = %v, want %v", site, got, auto)
		}
		if !strings.Contains(body, `value="`+pieLink+`"`) || !strings.Contains(body, "from bbcgoodfood.com") {
			t.Errorf("Sec-Fetch-Site %q: page lacks the link", site)
		}
	}
}

func TestHandleShare_VideosGoToTheForm(t *testing.T) {
	h, _ := newShareFixture(t, pie())
	w := httptest.NewRecorder()
	h.HandleShare(w, httptest.NewRequest(http.MethodGet, "/share?text=https://youtu.be/abc123", nil))
	if got, want := w.Header().Get("Location"), "/b/meals/new?import_url=https%3A%2F%2Fyoutu.be%2Fabc123"; got != want {
		t.Errorf("redirected to %q, want %q", got, want)
	}
}

func TestHandleImport_SavesOnce(t *testing.T) {
	h, meals := newShareFixture(t, pie())

	w := postShare(h, pieLink+"?utm_source=share", true)
	list := allMeals(t, meals)
	if len(list) != 1 {
		t.Fatalf("saved %d meals, want 1; body %s", len(list), w.Body)
	}
	m := list[0]
	if m.Name != "Pie <script>" || m.Ingredients[0] != "1 onion" || m.Instructions[0] != "Bake." || *m.Servings != 4 ||
		m.ImageURL != "https://example.com/pie.jpg" || m.Cuisine != "British" || m.Category != models.CategoryMain ||
		len(m.MealTypes) != 1 || len(m.Sources) != 1 || m.Sources[0].URL != pieLink {
		t.Errorf("saved %+v", m)
	}
	if got, want := w.Header().Get("HX-Replace-Url"), "/b/meals/"+m.ID; got != want {
		t.Errorf("HX-Replace-Url = %q, want %q", got, want)
	}
	body := w.Body.String()
	for _, want := range []string{"Saved to your meals.", `hx-delete="/b/meals/` + m.ID + `"`, "Pie &lt;script&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}

	body = postShare(h, pieLink, true).Body.String()
	if !strings.Contains(body, "You already have this one.") || strings.Contains(body, "Undo") {
		t.Error("second share does not say the recipe is already saved, or offers to undo it")
	}
	if n := len(allMeals(t, meals)); n != 1 {
		t.Errorf("%d meals after sharing twice, want 1", n)
	}

	w = postShare(h, pieLink, false)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/b/meals/"+m.ID {
		t.Errorf("without htmx: got %d to %q", w.Code, w.Header().Get("Location"))
	}
}

func TestHandleImport_SimultaneousSharesSaveOnce(t *testing.T) {
	h, meals := newShareFixture(t, pie())
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			postShare(h, pieLink, true)
		}()
	}
	wg.Wait()
	if n := len(allMeals(t, meals)); n != 1 {
		t.Errorf("saved %d meals, want 1", n)
	}
}

// The phone may drop the request by going back to the other app.
func TestHandleImport_FinishesAfterTheClientLeaves(t *testing.T) {
	h, meals := newShareFixture(t, pie())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest(http.MethodPost, "/share?url="+url.QueryEscape(pieLink), nil).WithContext(ctx)
	h.HandleImport(httptest.NewRecorder(), r)
	if n := len(allMeals(t, meals)); n != 1 {
		t.Errorf("saved %d meals, want 1", n)
	}
}

func TestHandleImport_Failures(t *testing.T) {
	tests := []struct {
		name    string
		scraper stubScraper
		want    string
	}{
		{"no recipe", stubScraper{err: scraper.ErrNoRecipeFound}, "No recipe found"},
		{"site down", stubScraper{err: errors.New("secret detail")}, "open the page"},
		{"no ingredients", stubScraper{data: &scraper.RecipeData{Name: "Pie"}}, "No recipe found"},
		{"no name", stubScraper{data: &scraper.RecipeData{Ingredients: []string{"1 onion"}}}, "No recipe found"},
	}
	for _, tt := range tests {
		h, meals := newShareFixture(t, tt.scraper)
		w := postShare(h, pieLink, true)
		body := w.Body.String()
		// htmx only shows a successful response.
		if w.Code != http.StatusOK || !strings.Contains(body, tt.want) {
			t.Errorf("%s: got %d, page lacks %q", tt.name, w.Code, tt.want)
		}
		if !strings.Contains(body, "/b/meals/new?import_url="+url.QueryEscape(pieLink)) {
			t.Errorf("%s: no way to fill it in by hand", tt.name)
		}
		if strings.Contains(body, "secret detail") {
			t.Errorf("%s: shows the internal error", tt.name)
		}
		if n := len(allMeals(t, meals)); n != 0 {
			t.Errorf("%s: saved %d meals", tt.name, n)
		}
	}
	h, _ := newShareFixture(t, pie())
	if w := postShare(h, "file:///etc/passwd", true); w.Code != http.StatusBadRequest {
		t.Errorf("file link: got %d, want 400", w.Code)
	}
}

func TestManifestShareTarget(t *testing.T) {
	data, err := static.FS.ReadFile("manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ShareTarget struct {
			Action, Method string
			Params         map[string]string
		} `json:"share_target"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	st := m.ShareTarget
	// Relative to /static/, so that it also works under a path prefix.
	if st.Action != "../share" || st.Method != "GET" || st.Params["text"] != "text" || st.Params["url"] != "url" {
		t.Errorf("share_target = %+v", st)
	}
}
