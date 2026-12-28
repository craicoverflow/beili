package meals

import (
	"context"
	"strings"
	"testing"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/templates/components"
)

func TestForm_IncludesDirtyGuard(t *testing.T) {
	var sb strings.Builder
	if err := Form(nil, nil, "", nil).Render(context.Background(), &sb); err != nil {
		t.Fatal(err)
	}
	out := sb.String()
	if !strings.Contains(out, "beforeunload") {
		t.Error("form should warn before discarding unsaved changes (beforeunload handler missing)")
	}
}

func TestForm_ImportProposalPrefillsCreateForm(t *testing.T) {
	prep, cook, servings := 11, 22, 7
	meal := &models.Meal{
		Name: "Soup <script>x</script>", Description: "Warming", Category: models.CategoryBaking,
		MealTypes: models.MealTypes{models.MealTypeLunch}, Cuisine: "Thai",
		PrepTime: &prep, CookTime: &cook, Servings: &servings, ImageURL: "https://example.com/soup.jpg",
		Ingredients: models.StringList{"1 l stock"}, Instructions: models.StringList{"Boil it."}, Notes: "Freezes well",
	}
	sources := []models.Source{{Type: models.SourceTypeURL, URL: "https://example.com/soup", Title: "Soup blog"}}
	var sb strings.Builder
	err := ImportProposalForm(meal, sources, "/b/proposals/1/import", "/b/proposals/1/discard", "/b", nil).
		Render(context.Background(), &sb)
	if err != nil {
		t.Fatal(err)
	}
	out := sb.String()
	for _, want := range []string{
		"Soup &lt;script&gt;", "Warming", `value="baking" checked`, `value="lunch" checked`, `value="Thai"`,
		`value="11"`, `value="22"`, `value="7"`, `value="https://example.com/soup.jpg"`, `value="1 l stock"`,
		"Boil it.", "Freezes well", `value="https://example.com/soup"`, `value="Soup blog"`,
		`action="/b/proposals/1/import"`, `action="/b/proposals/1/discard"`, "Add Meal", "beforeunload",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	for _, absent := range []string{"<script>x", "_method", "Save Changes", "Import from URL", "scrape-preview", "import_url"} {
		if strings.Contains(out, absent) {
			t.Errorf("form has %q", absent)
		}
	}
	// The dirty guard watches the first form[action], which must be the meal's.
	if strings.Index(out, "/proposals/1/import") > strings.Index(out, "/proposals/1/discard") {
		t.Error("discard form precedes the meal form")
	}
}

func TestForm_SourceRowKeepsEveryField(t *testing.T) {
	for _, st := range models.AllSourceTypes {
		src := models.Source{Type: st, Title: "a title", URL: "https://example.com/r", PageReference: "p.42", Notes: "a note"}
		var sb strings.Builder
		if err := components.SourceRow(3, src, "").Render(context.Background(), &sb); err != nil {
			t.Fatal(err)
		}
		out := sb.String()
		for name, value := range map[string]string{
			"source_title_3": src.Title, "source_url_3": src.URL,
			"source_page_3": src.PageReference, "source_notes_3": src.Notes,
		} {
			if n := strings.Count(out, `name="`+name+`"`); n != 1 {
				t.Errorf("%s: %d inputs named %s", st, n, name)
			}
			if !strings.Contains(out, `value="`+value+`"`) {
				t.Errorf("%s: lost %s", st, name)
			}
		}
	}
}
