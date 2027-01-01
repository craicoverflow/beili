package cooking

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/craicoverflow/beili/internal/shopping"
)

// words builds a set of stemmed words.
func words(s string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		m[stem(w)] = true
	}
	return m
}

// descriptors say which kind of ingredient, or are ordinary recipe words, so
// they never identify an ingredient by themselves: "red" is not a red onion,
// and "minutes" is not a minute steak.
var descriptors = words(`
	a an and any for from in into of on or plus the to with your
	red green yellow white black brown golden dark light pink purple
	fresh dried dry frozen tinned canned raw cooked ground grated chopped sliced crushed minced
	hot cold warm sweet sour bitter spicy mild smoked salted unsalted toasted roasted
	large small medium big baby mini thick thin fine coarse flat long short round whole half
	plain double single heavy extra virgin lean boneless skinless skin bone free range good quality
	self raising low sodium reduced fat full semi skimmed unsweetened creamy crispy soft hard
	mixed mix mixture minute hour second cooking baking stir fry roast grill slow easy instant quick
	spring summer winter little top taste serve serving optional kind piece
	chinese thai indian italian greek french english irish spanish mexican japanese korean mediterranean
	sauce powder paste seasoning topping filling dressing salad soup stew sheet cube
	curry pie wedge chunk strip stick cap pocket head bulb style brand
`)

// products are words that make something new out of the word before them. The
// first word of "coconut milk" or "garlic powder" does not identify it, and
// "chicken" followed by "stock" in a step is not the chicken.
var products = words(`
	stock broth sauce paste powder oil vinegar puree seasoning cube flakes milk cream butter mustard
	flour sugar wine bread breadcrumbs noodles seeds jelly jam syrup extract essence ketchup
	mayonnaise soda crackers
`)

// partsOf are product words that a cook gets from the plain ingredient, so
// "lemon juice" in a step does mean the lemon.
var partsOf = words(`juice zest`)

// families let a step name a kind of ingredient: "sprinkle over the cheese".
var families = map[string]map[string]bool{
	stem("cheese"): words(`parmesan cheddar mozzarella gruyere feta ricotta pecorino halloumi mascarpone gouda emmental brie`),
	stem("pasta"):  words(`spaghetti penne orzo linguine tagliatelle fusilli rigatoni macaroni fettuccine pappardelle lasagne conchiglie farfalle`),
}

// How well a mention fits an ingredient. Only the best fit found is kept.
const (
	fitNone     = iota
	fitFamily   // "cheese" for parmesan
	fitModifier // "chicken" for chicken thighs
	fitHead     // "onion" for red onion
	fitFull     // "red onion" for red onion
)

// stem reduces a word to what its singular and plural share, without accents.
func stem(w string) string {
	w = fold(strings.ToLower(w))
	switch w {
	case "leaves":
		return "leaf"
	case "halves":
		return "half"
	case "loaves":
		return "loaf"
	}
	return shopping.Key(w)
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c",
)

func fold(s string) string { return accents.Replace(s) }

type token struct {
	start, end int
	stem       string
}

// tokenise splits text into runs of letters.
func tokenise(text string) []token {
	var out []token
	start := -1
	flush := func(end int) {
		if start >= 0 {
			out = append(out, token{start, end, stem(text[start:end])})
			start = -1
		}
	}
	for i, r := range text {
		switch {
		case unicode.IsLetter(r):
			if start < 0 {
				start = i
			}
		default:
			flush(i)
		}
	}
	flush(len(text))
	return out
}

// candidate is one way of naming an ingredient, as stemmed words.
type candidate struct {
	ingredient int
	words      []string
}

type matcher struct {
	candidates []candidate
	// peppercorns are the ingredients "salt and pepper" can mean.
	peppercorns map[int]bool
	longest     int
}

var alternativesRe = regexp.MustCompile(`(?i)\s+(?:and|or)\s+|\s*[/&]\s*`)

func newMatcher(ingredients []Ingredient) *matcher {
	m := &matcher{peppercorns: map[int]bool{}}
	for i, ing := range ingredients {
		// "Salt and black pepper" and "vegetable or chicken stock" name two
		// things; in the second, both are stock.
		parts := alternativesRe.Split(ing.Name, -1)
		last := stems(parts[len(parts)-1])
		for _, part := range parts {
			ws := stems(part)
			if len(ws) == 0 {
				continue
			}
			if len(last) > 1 && products[last[len(last)-1]] && !products[ws[len(ws)-1]] {
				ws = append(ws, last[len(last)-1])
			}
			m.candidates = append(m.candidates, candidate{i, ws})
			m.longest = max(m.longest, len(ws))

			if ws[len(ws)-1] == stem("pepper") && (len(ws) == 1 || contains(ws, "black") || contains(ws, "white") || contains(ws, "ground")) ||
				contains(ws, stem("peppercorns")) {
				m.peppercorns[i] = true
			}
		}
	}
	return m
}

func stems(s string) []string {
	var out []string
	for _, t := range tokenise(s) {
		out = append(out, t.stem)
	}
	return out
}

func contains(ws []string, w string) bool {
	for _, x := range ws {
		if x == w {
			return true
		}
	}
	return false
}

var afterSaltRe = regexp.MustCompile(`(?i)\bsalt\s*(?:and|&|,|or)\s*(?:freshly\s+)?(?:ground\s+)?$`)

// find returns the ingredient mentions in text that do not overlap taken. At
// each word the longest phrase that names an ingredient wins.
func (m *matcher) find(text string, taken []mark) []mark {
	toks := tokenise(text)
	var marks []mark
	for i := 0; i < len(toks); {
		n, found := m.at(text, toks[i:])
		// The cloves in "garlic cloves" are not the spice.
		if n == 1 && i > 0 && toks[i].stem == stem("cloves") && toks[i-1].stem == stem("garlic") {
			n = 0
		}
		if n == 0 || overlaps(toks[i].start, toks[i+n-1].end, taken) {
			i++
			continue
		}
		marks = append(marks, mark{start: toks[i].start, end: toks[i+n-1].end, ingredients: found})
		i += n
	}
	return marks
}

// at returns how many of the leading words of toks name ingredients, and which.
func (m *matcher) at(text string, toks []token) (int, []int) {
	for n := min(m.longest, adjacent(text, toks)); n > 0; n-- {
		phrase := toks[:n]
		best := fitNone
		var found []int
		for _, c := range m.candidates {
			fit := c.fit(phrase)
			if fit == fitNone || fit < best {
				continue
			}
			if fit > best {
				best, found = fit, nil
			}
			if len(found) == 0 || found[len(found)-1] != c.ingredient {
				found = append(found, c.ingredient)
			}
		}
		if best == fitNone {
			continue
		}
		// "garlic" in "garlic powder" is something else.
		if adjacent(text, toks) > n && products[toks[n].stem] {
			return 0, nil
		}
		if n == 1 && phrase[0].stem == stem("pepper") && afterSaltRe.MatchString(text[:phrase[0].start]) {
			found = m.onlyPeppercorns(found)
		}
		if len(found) == 0 {
			return 0, nil
		}
		return n, found
	}
	return 0, nil
}

func (m *matcher) onlyPeppercorns(in []int) []int {
	var out []int
	for _, i := range in {
		if m.peppercorns[i] {
			out = append(out, i)
		}
	}
	return out
}

// fit reports how well phrase names c.
func (c candidate) fit(phrase []token) int {
	n := len(phrase)
	for at := 0; at+n <= len(c.words); at++ {
		if !matchesAt(c.words[at:], phrase) {
			continue
		}
		switch {
		case n == len(c.words):
			if n == 1 && descriptors[phrase[0].stem] && !products[phrase[0].stem] {
				return fitNone
			}
			return fitFull
		case allDescriptors(phrase):
			continue
		case at+n == len(c.words):
			return fitHead
		case !products[c.head()] && !partsOf[c.head()]:
			return fitModifier
		}
	}
	if n == 1 {
		if family := families[phrase[0].stem]; family != nil {
			for _, w := range c.words {
				if family[w] && !products[c.head()] {
					return fitFamily
				}
			}
		}
	}
	return fitNone
}

func (c candidate) head() string { return c.words[len(c.words)-1] }

func matchesAt(ws []string, phrase []token) bool {
	for i, t := range phrase {
		if ws[i] != t.stem {
			return false
		}
	}
	return true
}

func allDescriptors(phrase []token) bool {
	for _, t := range phrase {
		if !descriptors[t.stem] {
			return false
		}
	}
	return true
}

// adjacent counts the leading words with only spaces or hyphens between them.
func adjacent(text string, toks []token) int {
	n := 1
	for n < len(toks) && strings.Trim(text[toks[n-1].end:toks[n].start], " -\u00a0") == "" {
		n++
	}
	return n
}

func overlaps(start, end int, marks []mark) bool {
	for _, m := range marks {
		if start < m.end && m.start < end {
			return true
		}
	}
	return false
}
