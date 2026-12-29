// Package shopping defines the one format for shopping list items: how a stored
// ingredient line is read into a name and an amount, and how the two are
// written so that they read back the same.
package shopping

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/craicoverflow/beili/internal/ingredient"
)

// Quantity is a value in one unit. Unit is "g", "ml", "" (a bare count), a
// singular count unit such as "clove", or a package such as "400g can".
type Quantity struct {
	Unit  string
	Value float64
}

// Amount is how much of an ingredient is wanted: one Quantity per unit, in
// first-seen order.
type Amount []Quantity

func (a Amount) add(q Quantity) Amount {
	for i := range a {
		if a[i].Unit == q.Unit {
			a[i].Value = snap(a[i].Value + q.Value)
			return a
		}
	}
	return append(a, q)
}

// ParseLine reads a stored ingredient line. The amount is not rounded. A line
// with no readable amount, or an amount with no name, is all name.
func ParseLine(line string) (name string, amount Amount) {
	s := strings.TrimSpace(line)
	q, rest, ok := scanQuantity(s, skipBracket)
	if !ok {
		return capitalise(dropPrep(s)), nil
	}
	name = trimPrep(ofRe.ReplaceAllString(strings.TrimSpace(rest), ""))
	if name == "" {
		return capitalise(s), nil
	}
	return capitalise(name), Amount{q}
}

// ParseAmount reads a written amount such as "2 cloves + 10g". It reports false
// if any part of s is not a quantity.
func ParseAmount(s string) (Amount, bool) {
	var a Amount
	for part := range strings.SplitSeq(s, "+") {
		q, rest, ok := scanQuantity(strings.TrimSpace(part), func(s string) string { return s })
		if !ok || strings.TrimSpace(rest) != "" {
			return nil, false
		}
		a = a.add(q)
	}
	return a, true
}

const glyphs = "¼½¾⅓⅔⅛⅜⅝⅞"

var glyphValues = map[string]float64{
	"¼": 0.25, "½": 0.5, "¾": 0.75, "⅓": 1.0 / 3, "⅔": 2.0 / 3,
	"⅛": 0.125, "⅜": 0.375, "⅝": 0.625, "⅞": 0.875,
}

var (
	// Groups: mixed fraction (1-3), fraction (4-5), number with an optional
	// glyph (6-7), lone glyph (8).
	numberRe = regexp.MustCompile(`^(?:(\d+)\s+(\d+)\s*/\s*(\d+)|(\d+)\s*/\s*(\d+)|(\d+(?:\.\d+)?)(?:\s*([` + glyphs + `]))?|([` + glyphs + `]))`)
	rangeRe  = regexp.MustCompile(`^(?:\s*[-–—]\s*|\s+(?:to|or)\s+)`)
	timesRe  = regexp.MustCompile(`^\s*[x×](?:\s+|([\d` + glyphs + `]))`)
	flOzRe   = regexp.MustCompile(`(?i)^fl\.?\s*oz`)
	ofRe     = regexp.MustCompile(`(?i)^of(?:\s+|$)`)
)

// containers are the words that make a preceding weight or volume a package
// size. It copies containerWords in internal/scaling, keyed by either form.
var containers = func() map[string]string {
	m := map[string]string{"box": "box", "boxes": "box"}
	for _, w := range []string{"can", "tin", "pack", "packet", "jar", "bottle", "block", "ball", "bag", "carton", "pot", "tub", "sachet"} {
		m[w], m[w+"s"] = w, w
	}
	return m
}()

// scanQuantity reads the quantity at the start of s and returns what follows
// it. skip is applied after a unit, to step over a note standing there.
func scanQuantity(s string, skip func(string) string) (Quantity, string, bool) {
	n, rest, ok := scanRange(s)
	if !ok {
		return Quantity{}, "", false
	}

	if m := timesRe.FindStringSubmatchIndex(rest); m != nil {
		end := m[1]
		if m[2] >= 0 {
			end = m[2] // the digit after "x" belongs to the size
		}
		after := rest[end:]
		if size, sizeRest, ok := scanRange(after); ok {
			if unit, unitRest := scanWord(sizeRest); unit != "" {
				if v, base, ok := ingredient.ToMetric(size, unit); ok {
					unitRest = skip(unitRest)
					if c, cRest := scanContainer(unitRest); c != "" {
						return Quantity{measure(v, base) + " " + c, n}, skip(cRest), true
					}
					return Quantity{base, snap(n * v)}, unitRest, true
				}
			}
		}
		return Quantity{"", n}, after, true
	}

	if unit, unitRest := scanWord(rest); unit != "" {
		if v, base, ok := ingredient.ToMetric(n, unit); ok {
			unitRest = skip(unitRest)
			if c, cRest := scanContainer(unitRest); c != "" {
				return Quantity{measure(v, base) + " " + c, 1}, skip(cRest), true
			}
			return Quantity{base, snap(v)}, unitRest, true
		}
		if u := ingredient.CountSingular(unit); u != "" {
			return Quantity{u, n}, skip(unitRest), true
		}
	}

	// A bare count stands apart from what follows: "7up" is a name.
	if r, _ := utf8.DecodeRuneInString(rest); rest != "" && !unicode.IsSpace(r) {
		return Quantity{}, "", false
	}
	return Quantity{"", n}, rest, true
}

// scanRange reads a positive number, or a range, which counts as its upper end:
// the second number, since "900-1.1 kg" is how scaling writes a range.
func scanRange(s string) (float64, string, bool) {
	n, rest, ok := scanNumber(s)
	if !ok {
		return 0, "", false
	}
	if sep := rangeRe.FindString(rest); sep != "" {
		if upper, upperRest, ok := scanNumber(rest[len(sep):]); ok {
			n, rest = upper, upperRest
		}
	}
	return n, rest, n > 0
}

func scanNumber(s string) (float64, string, bool) {
	m := numberRe.FindStringSubmatch(s)
	if m == nil {
		return 0, "", false
	}
	atof := func(s string) float64 {
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
	var v float64
	switch {
	case m[1] != "":
		v = atof(m[1]) + atof(m[2])/atof(m[3])
	case m[4] != "":
		v = atof(m[4]) / atof(m[5])
	default:
		v = atof(m[6]) + glyphValues[m[7]+m[8]]
	}
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return 0, "", false
	}
	return v, s[len(m[0]):], true
}

// scanWord reads the next whole word, which may be a unit. It returns "" if
// what follows is not a word that ends cleanly, so "g" is never cut from
// "garlic" or "gâteaux".
func scanWord(s string) (word, rest string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	end := len(flOzRe.FindString(s))
	if end > 0 {
		word = "fl oz"
	} else {
		end = strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
		if end < 0 {
			end = len(s)
		}
		word = s[:end]
	}
	rest = s[end:]
	if r, _ := utf8.DecodeRuneInString(rest); rest != "" && !unicode.IsSpace(r) && !strings.ContainsRune(".,()", r) {
		return "", s
	}
	return word, strings.TrimPrefix(rest, ".")
}

func scanContainer(s string) (container, rest string) {
	word, rest := scanWord(s)
	if c, ok := containers[strings.ToLower(word)]; ok {
		return c, rest
	}
	return "", s
}

// skipBracket steps over a bracket at the start of s: the "(400 g)" in
// "2 cans (400 g) tomatoes".
func skipBracket(s string) string {
	t := strings.TrimLeftFunc(s, unicode.IsSpace)
	if !strings.HasPrefix(t, "(") {
		return s
	}
	if _, after, ok := strings.Cut(t, ")"); ok {
		return after
	}
	return s
}

// dropPrep is trimPrep for text that must stay a name: if nothing would be
// left, as with "(optional) salt", it is all kept.
func dropPrep(s string) string {
	if name := trimPrep(s); name != "" {
		return name
	}
	return s
}

// trimPrep drops everything from the first comma or bracket. A comma between
// digits is part of a number.
func trimPrep(s string) string {
	digit := func(i int) bool { return i >= 0 && i < len(s) && s[i] >= '0' && s[i] <= '9' }
	for i, r := range s {
		if r == '(' || r == ',' && (!digit(i-1) || !digit(i+1)) {
			s = s[:i]
			break
		}
	}
	return strings.TrimSpace(s)
}

func capitalise(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// snap removes float noise left by unit conversion.
func snap(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

// measure writes a weight or volume, in kg or l from 1000.
func measure(v float64, base string) string {
	v = snap(v)
	if v >= 1000 {
		v /= 1000
		base = map[string]string{"g": "kg", "ml": "l"}[base]
	}
	return number(v) + base
}

func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
