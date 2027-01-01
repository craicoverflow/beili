// Package cooking prepares a recipe for Cook Mode: it splits ingredient lines
// into amount, name and prep, and finds the ingredients and times mentioned in
// each step so the page can make them tappable.
//
// Matching is deterministic and works on the text as displayed, so it runs
// after scaling. When a word could mean several ingredients ("oil" with both
// olive and vegetable oil listed) all of them are returned: showing one too
// many is better than confidently showing the wrong one.
package cooking

import (
	"html"
	"sort"
	"strings"

	"github.com/craicoverflow/beili/internal/shopping"
)

// Ingredient is an ingredient line split for display. Amount and Prep may be
// empty; Name never is for a non-empty line.
type Ingredient struct {
	Amount string // "500 g", "2 cloves"
	Name   string // "Carrots"
	Prep   string // "peeled and sliced"
	// Steps are the indexes of the steps that mention it, in order.
	Steps []int
}

// Segment is a run of step text. At most one of Ingredients and Timer is set.
type Segment struct {
	Text        string
	Ingredients []int // indexes into Recipe.Ingredients
	Timer       *Timer
}

// Step is one instruction, split into segments that join back to its text.
type Step struct {
	Segments []Segment
	// Ingredients are the indexes of all ingredients mentioned, in order of
	// first mention.
	Ingredients []int
}

// Recipe is a recipe prepared for Cook Mode.
type Recipe struct {
	Ingredients []Ingredient
	Steps       []Step
}

// Prepare builds the Cook Mode view of a recipe from its (scaled) lines.
// Blank steps are dropped.
func Prepare(ingredients, instructions []string) Recipe {
	r := Recipe{}
	for _, line := range ingredients {
		r.Ingredients = append(r.Ingredients, parseIngredient(html.UnescapeString(line)))
	}
	m := newMatcher(r.Ingredients)
	for _, line := range instructions {
		text := strings.TrimSpace(html.UnescapeString(line))
		if text == "" {
			continue
		}
		step := m.step(text)
		for _, i := range step.Ingredients {
			r.Ingredients[i].Steps = append(r.Ingredients[i].Steps, len(r.Steps))
		}
		r.Steps = append(r.Steps, step)
	}
	return r
}

// parseIngredient splits a line around the name that internal/shopping reads
// from it, so both parts of the app agree on what the ingredient is called.
func parseIngredient(line string) Ingredient {
	line = strings.TrimSpace(line)
	name, amount := shopping.ParseLine(line)
	at := strings.Index(strings.ToLower(line), strings.ToLower(name))
	if name == "" || at < 0 || at+len(name) > len(line) {
		return Ingredient{Name: line}
	}
	ing := Ingredient{Name: name, Prep: trimNote(line[at+len(name):])}
	if len(amount) > 0 {
		ing.Amount = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line[:at]), " of"))
	}
	return ing
}

// trimNote strips the punctuation joining a prep note to its ingredient.
func trimNote(s string) string {
	s = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), ","))
	if strings.HasPrefix(s, "(") && strings.Index(s, ")") == len(s)-1 {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s)
}

// mark is a tappable stretch of step text.
type mark struct {
	start, end  int
	ingredients []int
	timer       *Timer
}

func (m *matcher) step(text string) Step {
	marks := findTimers(text)
	marks = append(marks, m.find(text, marks)...)
	sort.Slice(marks, func(i, j int) bool { return marks[i].start < marks[j].start })

	var step Step
	seen := map[int]bool{}
	pos := 0
	for _, mk := range marks {
		if mk.start > pos {
			step.Segments = append(step.Segments, Segment{Text: text[pos:mk.start]})
		}
		step.Segments = append(step.Segments, Segment{
			Text: text[mk.start:mk.end], Ingredients: mk.ingredients, Timer: mk.timer,
		})
		pos = mk.end
		for _, i := range mk.ingredients {
			if !seen[i] {
				seen[i] = true
				step.Ingredients = append(step.Ingredients, i)
			}
		}
	}
	if pos < len(text) {
		step.Segments = append(step.Segments, Segment{Text: text[pos:]})
	}
	return step
}
