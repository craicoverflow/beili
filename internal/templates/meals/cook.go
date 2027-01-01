package meals

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/a-h/templ"

	"github.com/craicoverflow/beili/internal/cooking"
	"github.com/craicoverflow/beili/internal/models"
)

// hasSteps reports whether there is anything for Cook Mode to show.
func hasSteps(meal *models.Meal) bool {
	for _, s := range meal.Instructions {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

// stepText renders a step with its ingredients and times as buttons. It is
// written by hand because templ adds spaces between elements, which would put
// one before the full stop in "add the carrots."
func stepText(step cooking.Step) templ.Component {
	return templ.ComponentFunc(func(_ context.Context, w io.Writer) error {
		var b strings.Builder
		for _, s := range step.Segments {
			text := templ.EscapeString(s.Text)
			switch {
			case len(s.Ingredients) > 0:
				fmt.Fprintf(&b, `<button type="button" class="cook-mention" aria-haspopup="dialog" data-show-ingredients="%s">%s</button>`, joinInts(s.Ingredients), text)
			case s.Timer != nil:
				fmt.Fprintf(&b, `<button type="button" class="cook-mention cook-timer" aria-label="Start timer: %s" data-start-timer="%d">%s</button>`, text, s.Timer.Seconds, text)
			default:
				b.WriteString(text)
			}
		}
		_, err := io.WriteString(w, b.String())
		return err
	})
}

func joinInts(ns []int) string {
	return strings.Trim(strings.Join(strings.Fields(fmt.Sprint(ns)), ","), "[]")
}

func ingredientLabel(ing cooking.Ingredient) string {
	if ing.Amount == "" {
		return ing.Name
	}
	return ing.Amount + " " + ing.Name
}
