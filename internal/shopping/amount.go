package shopping

import (
	"math"
	"strings"

	"github.com/craicoverflow/beili/internal/ingredient"
)

// Rounded returns a copy of a with each value rounded up to a whole g, ml or
// count, leaving out any that are zero. A value within 0.001 above a whole
// number counts as that number.
func (a Amount) Rounded() Amount {
	var out Amount
	for _, q := range a {
		if q.Value <= 0 {
			continue
		}
		// snap first, so that exactly 0.001 above is not lost to float noise.
		q.Value = math.Max(1, math.Ceil(snap(q.Value-0.001)))
		out = append(out, q)
	}
	return out
}

// String writes the rounded amount, e.g. "2 cloves + 10g". ParseAmount reads
// it back as Rounded returns it.
func (a Amount) String() string {
	var parts []string
	for _, q := range a.Rounded() {
		parts = append(parts, q.String())
	}
	return strings.Join(parts, " + ")
}

// String writes q as it stands, without rounding.
func (q Quantity) String() string {
	switch {
	case q.Unit == "g" || q.Unit == "ml":
		return measure(q.Value, q.Unit)
	case q.Unit == "":
		return number(q.Value)
	case ingredient.CountSingular(q.Unit) == "":
		return number(q.Value) + " x " + q.Unit
	case q.Value > 1:
		return number(q.Value) + " " + ingredient.CountPlural(q.Unit)
	default:
		return number(q.Value) + " " + q.Unit
	}
}

// Format writes a shopping list item: "Name (amount)", or just the name when
// there is no amount.
func Format(name string, a Amount) string {
	name = capitalise(name)
	if s := a.String(); s != "" {
		return name + " (" + s + ")"
	}
	return name
}
