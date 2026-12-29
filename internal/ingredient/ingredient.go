// Package ingredient defines the canonical stored form of a recipe
// ingredient line and the deterministic rules for producing and reading it.
//
// The AI only parses a free-text line into fields (Parsed); everything that
// affects numbers — unit conversion, rounding, wording — happens here so that
// stored lines are always something internal/scaling can scale exactly:
//
//	"500 g carrots, sliced"   metric amount + name + optional prep note
//	"3 carrots"               bare count
//	"2 cloves garlic"         count unit
//	"Salt, to taste"          no amount
package ingredient

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/craicoverflow/beili/internal/scaling"
)

// Parsed is a free-text ingredient line broken into fields, with the unit as
// written in the source (e.g. "cup", "oz"). Qty 0 means "no amount".
type Parsed struct {
	Qty  float64
	Unit string
	Name string
	Prep string
}

// metric conversions into g or ml. Values follow the table the app has always
// used for imperial -> metric.
var toMetric = map[string]struct {
	factor float64
	base   string
}{
	"g": {1, "g"}, "gram": {1, "g"}, "grams": {1, "g"},
	"kg": {1000, "g"}, "kilogram": {1000, "g"}, "kilograms": {1000, "g"},
	"mg": {0.001, "g"},
	"ml": {1, "ml"}, "millilitre": {1, "ml"}, "millilitres": {1, "ml"}, "milliliter": {1, "ml"}, "milliliters": {1, "ml"},
	"cl": {10, "ml"}, "dl": {100, "ml"},
	"l": {1000, "ml"}, "litre": {1000, "ml"}, "litres": {1000, "ml"}, "liter": {1000, "ml"}, "liters": {1000, "ml"},
	"tsp": {5, "ml"}, "teaspoon": {5, "ml"}, "teaspoons": {5, "ml"},
	"tbsp": {15, "ml"}, "tablespoon": {15, "ml"}, "tablespoons": {15, "ml"},
	"cup": {240, "ml"}, "cups": {240, "ml"},
	"floz": {30, "ml"}, "fl oz": {30, "ml"},
	"pint": {568, "ml"}, "pints": {568, "ml"},
	"oz": {28, "g"}, "ounce": {28, "g"}, "ounces": {28, "g"},
	"lb": {454, "g"}, "lbs": {454, "g"}, "pound": {454, "g"}, "pounds": {454, "g"},
}

// countUnits are non-metric units kept as words and understood by the scaler.
var countUnits = map[string]string{
	"clove": "cloves", "can": "cans", "tin": "tins", "pack": "packs", "packet": "packets",
	"slice": "slices", "bunch": "bunches", "handful": "handfuls", "pinch": "pinches",
	"stick": "sticks", "sprig": "sprigs", "stalk": "stalks", "rasher": "rashers", "fillet": "fillets",
}

// acceptedMetricUnits are the toMetric units a caller supplying structured
// ingredients may use. Imperial ones are left out because their conversion is
// only approximate, and mg because it rounds to nothing useful.
var acceptedMetricUnits = map[string]bool{
	"g": true, "gram": true, "grams": true,
	"kg": true, "kilogram": true, "kilograms": true,
	"ml": true, "millilitre": true, "millilitres": true, "milliliter": true, "milliliters": true,
	"cl": true, "dl": true,
	"l": true, "litre": true, "litres": true, "liter": true, "liters": true,
	"tsp": true, "teaspoon": true, "teaspoons": true,
	"tbsp": true, "tablespoon": true, "tablespoons": true,
}

// numerals are the characters that make text read as containing an amount.
const numerals = "0123456789¼½¾⅓⅔⅛⅜⅝⅞"

// minMetric is the smallest g or ml amount Canonical can write without
// rounding it up.
const minMetric = 0.1

// IsAcceptedUnit reports whether unit is metric, a count unit or empty.
func IsAcceptedUnit(unit string) bool {
	u := strings.ToLower(strings.TrimSpace(unit))
	return u == "" || acceptedMetricUnits[u] || CountSingular(u) != ""
}

// Validate reports why p cannot be stored faithfully. Canonical silently
// converts, drops or rounds such input, so callers that must not change what
// they were given check here first.
func Validate(p Parsed) error {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return errors.New("ingredient has no name: give each ingredient a name")
	}
	if first, _ := utf8.DecodeRuneInString(name); strings.ContainsRune(numerals, first) {
		return fmt.Errorf("ingredient %q: name starts with a number: put the amount in qty and unit", name)
	}
	if strings.ContainsAny(strings.TrimSpace(p.Prep), numerals) {
		return fmt.Errorf("ingredient %q: prep %q contains a number and would be dropped: put amounts in qty and unit, and describe the preparation in words", name, p.Prep)
	}
	if p.Qty < 0 {
		return fmt.Errorf("ingredient %q: qty is negative: use 0 for no amount", name)
	}
	unit := strings.ToLower(strings.TrimSpace(p.Unit))
	if unit != "" && p.Qty == 0 {
		return fmt.Errorf("ingredient %q: unit %q has no quantity: set qty or remove the unit", name, p.Unit)
	}
	if !IsAcceptedUnit(unit) {
		return fmt.Errorf("ingredient %q: unit %q is not accepted: convert to metric and use g, kg, ml, cl, dl, l, tsp, tbsp, a count unit such as clove or tin, or no unit", name, p.Unit)
	}
	if p.Qty > 0 && acceptedMetricUnits[unit] && p.Qty*toMetric[unit].factor < minMetric {
		return fmt.Errorf("ingredient %q: %v %s is under 0.1 g / 0.1 ml and would be rounded up: use at least 0.1, or give no amount", name, p.Qty, unit)
	}
	return nil
}

// CountPlural returns the plural of the count unit written as u, in either
// form and any case, or "" if u is not a count unit.
func CountPlural(u string) string {
	return countUnits[CountSingular(u)]
}

// CountSingular returns the singular of the count unit written as u, in either
// form and any case, or "" if u is not a count unit.
func CountSingular(u string) string {
	u = strings.ToLower(u)
	for s, p := range countUnits {
		if u == s || u == p {
			return s
		}
	}
	return ""
}

// ToMetric converts qty of a weight or volume unit, in any case, into g or ml.
// ok is false if unit is not one.
func ToMetric(qty float64, unit string) (value float64, base string, ok bool) {
	m, ok := toMetric[strings.ToLower(unit)]
	if !ok {
		return 0, "", false
	}
	return qty * m.factor, m.base, true
}

// Canonical builds the stored ingredient line from a parsed one.
func Canonical(p Parsed) string {
	name := strings.TrimSpace(p.Name)
	prep := strings.TrimSpace(p.Prep)
	// A number in the note would be scaled independently of the real amount
	// (or be left stale), so notes with digits are dropped.
	if strings.ContainsAny(prep, numerals) {
		prep = ""
	}
	if name == "" {
		return ""
	}
	tail := name
	if prep != "" {
		tail += ", " + prep
	}
	if p.Qty <= 0 {
		return capitalise(tail)
	}

	unit := strings.ToLower(strings.TrimSpace(p.Unit))
	if m, ok := toMetric[unit]; ok {
		num, u := scaling.FormatMetric(p.Qty*m.factor, m.base)
		return num + " " + u + " " + tail
	}
	if CountSingular(unit) != "" {
		w := CountSingular(unit)
		if p.Qty > 1 {
			w = CountPlural(unit)
		}
		return trim(p.Qty) + " " + w + " " + tail
	}
	return trim(p.Qty) + " " + tail
}

func trim(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

func capitalise(s string) string {
	for _, r := range s {
		return strings.ToUpper(string(r)) + s[len(string(r)):]
	}
	return s
}
