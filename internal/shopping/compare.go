package shopping

import (
	"slices"
	"strings"

	"github.com/craicoverflow/beili/internal/ourgroceries"
)

// Status is what has to be done about one ingredient, given what is already on
// the list.
type Status string

const (
	StatusAdd     Status = "add"     // not on the list
	StatusCovered Status = "covered" // the list has enough
	StatusCheck   Status = "check"   // on the list, but it cannot be told whether there is enough
	StatusTopUp   Status = "top_up"  // the list has some of every unit, but not enough
)

// Compared is an ingredient set against the list.
type Compared struct {
	Item   Item
	OnList Amount // every readable amount on the list, unrounded
	ToAdd  Amount // rounded; empty if covered or no amount is needed
	Status Status
}

// ListTotal is what the list holds of one ingredient.
type ListTotal struct {
	Amount     Amount // per unit, unrounded
	Unreadable bool   // a line for it has no readable amount
}

// ReadListLine reads a line of the shared list into a name and an amount, which
// is nil if there is none to read. The amount is the trailing bracket, else a
// leading amount, else the note; whichever does not read as one is skipped.
func ReadListLine(item ourgroceries.ListItem) (name string, amount Amount) {
	value := strings.TrimSpace(item.Value)
	if inner, ok := strings.CutSuffix(value, ")"); ok {
		if i := strings.LastIndex(inner, "("); i > 0 {
			if a, ok := ParseAmount(inner[i+1:]); ok {
				return strings.TrimSpace(inner[:i]), a
			}
		}
	}
	name, amount = ParseLine(value)
	if amount == nil {
		amount, _ = ParseAmount(item.Note)
	}
	return name, amount
}

// ListTotals adds up the lines that are not crossed off, keyed by the Key of
// their names. An ingredient with no line has no entry.
func ListTotals(onList []ourgroceries.ListItem) map[string]ListTotal {
	totals := map[string]ListTotal{}
	for _, item := range onList {
		if item.CrossedOff {
			continue
		}
		name, amount := ReadListLine(item)
		key := Key(name)
		t := totals[key]
		if amount == nil {
			t.Unreadable = true
		}
		for _, q := range amount {
			t.Amount = t.Amount.add(q)
		}
		totals[key] = t
	}
	return totals
}

// Compare works out what still has to be bought, keeping the order of items.
func Compare(items []Item, onList []ourgroceries.ListItem) []Compared {
	totals := ListTotals(onList)
	out := make([]Compared, len(items))
	for i, item := range items {
		total, listed := totals[Key(item.Name)]
		c := Compared{Item: item, OnList: total.Amount}

		var missing Amount
		unitMissing := false
		for _, q := range item.Needed {
			have := total.Amount.of(q.Unit)
			if diff := snap(q.Value - have); diff > 0.001 {
				missing = append(missing, Quantity{q.Unit, diff})
				unitMissing = unitMissing || have == 0
			}
		}
		c.ToAdd = missing.Rounded()

		switch {
		case !listed:
			c.Status = StatusAdd
		case len(missing) == 0:
			c.Status = StatusCovered
		case total.Unreadable || unitMissing:
			c.Status = StatusCheck
		default:
			c.Status = StatusTopUp
		}
		out[i] = c
	}
	return out
}

// of is the value a holds in unit, or zero.
func (a Amount) of(unit string) float64 {
	if i := slices.IndexFunc(a, func(q Quantity) bool { return q.Unit == unit }); i >= 0 {
		return a[i].Value
	}
	return 0
}
