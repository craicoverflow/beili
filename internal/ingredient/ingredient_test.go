package ingredient

import (
	"strings"
	"testing"

	"github.com/craicoverflow/beili/internal/scaling"
)

func TestCanonical(t *testing.T) {
	tests := []struct {
		in   Parsed
		want string
	}{
		{Parsed{500, "g", "carrots", "sliced"}, "500 g carrots, sliced"},
		{Parsed{1.5, "kg", "potatoes", ""}, "1.5 kg potatoes"},
		{Parsed{2, "cup", "flour", ""}, "480 ml flour"},
		{Parsed{1, "tbsp", "olive oil", ""}, "15 ml olive oil"},
		{Parsed{1, "tsp", "salt", ""}, "5 ml salt"},
		{Parsed{8, "oz", "butter", ""}, "220 g butter"},
		{Parsed{1, "lb", "beef mince", ""}, "450 g beef mince"},
		{Parsed{3, "", "carrots", ""}, "3 carrots"},
		{Parsed{2, "clove", "garlic", "crushed"}, "2 cloves garlic, crushed"},
		{Parsed{1, "clove", "garlic", ""}, "1 clove garlic"},
		{Parsed{0, "", "salt", "to taste"}, "Salt, to taste"},
		{Parsed{1000, "ml", "milk", ""}, "1 l milk"},
		{Parsed{0.75, "tsp", "table salt", "(use 1/2 teaspoon if salted)"}, "4 ml table salt"},
		{Parsed{1, "", "egg", "large"}, "1 egg, large"},
	}
	for _, tt := range tests {
		if got := Canonical(tt.in); got != tt.want {
			t.Errorf("Canonical(%+v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// Canonical lines must scale exactly: every amount scales by the ratio and
// nothing else in the line changes.
func TestCanonicalScales(t *testing.T) {
	tests := []struct {
		in    Parsed
		ratio float64
		want  string
	}{
		{Parsed{500, "g", "carrots", "sliced"}, 2, "1 kg carrots, sliced"},
		{Parsed{500, "g", "carrots", "sliced"}, 0.5, "250 g carrots, sliced"},
		{Parsed{240, "ml", "milk", ""}, 1.5, "360 ml milk"},
		{Parsed{3, "", "carrots", ""}, 2, "6 carrots"},
		{Parsed{1, "clove", "garlic", ""}, 3, "3 cloves garlic"},
		{Parsed{2, "clove", "garlic", "crushed"}, 0.5, "1 clove garlic, crushed"},
		{Parsed{0, "", "salt", "to taste"}, 2, "Salt, to taste"},
	}
	for _, tt := range tests {
		got := scaling.ScaleIngredient(Canonical(tt.in), tt.ratio)
		if got != tt.want {
			t.Errorf("scale(%q, %v) = %q, want %q", Canonical(tt.in), tt.ratio, got, tt.want)
		}
	}
}

func TestValidate_Accepts(t *testing.T) {
	tests := []struct {
		in   Parsed
		want string
	}{
		{Parsed{240, "g", "cherry tomatoes", "halved"}, "240 g cherry tomatoes, halved"},
		{Parsed{2, "tbsp", "olive oil", ""}, "30 ml olive oil"},
		{Parsed{500, "Grams", "flour", ""}, "500 g flour"},
		{Parsed{2, "teaspoons", "salt", ""}, "10 ml salt"},
		{Parsed{2, "litres", "stock", ""}, "2 l stock"},
		{Parsed{1, "clove", "garlic", ""}, "1 clove garlic"},
		{Parsed{2, "cloves", "garlic", ""}, "2 cloves garlic"},
		{Parsed{1, " tin ", "tomatoes", ""}, "1 tin tomatoes"},
		{Parsed{1, "bunch", "basil", ""}, "1 bunch basil"},
		{Parsed{3, "", "carrots", ""}, "3 carrots"},
		{Parsed{0, "", "salt", "to taste"}, "Salt, to taste"},
		{Parsed{0.1, "g", "saffron", ""}, "0.1 g saffron"},
	}
	for _, tt := range tests {
		if err := Validate(tt.in); err != nil {
			t.Errorf("Validate(%+v): %v", tt.in, err)
		}
		if got := Canonical(tt.in); got != tt.want {
			t.Errorf("Canonical(%+v) = %q; want %q", tt.in, got, tt.want)
		}
	}
}

func TestValidate_Rejects(t *testing.T) {
	type rejected struct {
		in   Parsed
		want []string // substrings the message must contain
	}
	tests := []rejected{
		{Parsed{1, "g", "flour", "cut into 2 pieces"}, []string{"flour", "prep", "number"}},
		{Parsed{1, "g", "flour", "use ½"}, []string{"flour", "prep", "number"}},
		{Parsed{1, "g", "  ", ""}, []string{"name"}},
		{Parsed{0, "", "2 eggs", ""}, []string{"2 eggs", "qty"}},
		{Parsed{0, "", "½ lemon", ""}, []string{"½ lemon", "qty"}},
		{Parsed{-1, "g", "flour", ""}, []string{"flour", "negative"}},
		{Parsed{0, "g", "flour", ""}, []string{"flour", "no quantity"}},
		{Parsed{0.05, "g", "saffron", ""}, []string{"saffron", "0.1"}},
		{Parsed{0.05, "ml", "vanilla", ""}, []string{"vanilla", "0.1"}},
	}
	for _, unit := range []string{"cup", "cups", "oz", "ounce", "lb", "pound", "pint", "fl oz", "floz", "mg", "dash", "slug"} {
		tests = append(tests, rejected{Parsed{1, unit, "milk", ""}, []string{"milk", unit, "g, kg, ml"}})
	}
	for _, tt := range tests {
		err := Validate(tt.in)
		if err == nil {
			t.Errorf("Validate(%+v): want error", tt.in)
			continue
		}
		for _, sub := range tt.want {
			if !strings.Contains(err.Error(), sub) {
				t.Errorf("Validate(%+v) = %q; want it to mention %q", tt.in, err, sub)
			}
		}
	}
}

func TestIsAcceptedUnit(t *testing.T) {
	accepted := []string{"", " ", "G", " kg ", "millilitres", "milliliter", "cl", "dl", "liters", "tsp", "tablespoons"}
	for s, p := range countUnits {
		accepted = append(accepted, s, p)
	}
	for _, u := range accepted {
		if !IsAcceptedUnit(u) {
			t.Errorf("IsAcceptedUnit(%q) = false", u)
		}
	}
	for _, u := range []string{"cup", "Cups", "oz", "ounces", "lb", "lbs", "pounds", "pints", "fl oz", "mg", "dash"} {
		if IsAcceptedUnit(u) {
			t.Errorf("IsAcceptedUnit(%q) = true", u)
		}
	}
}

func TestToMetric(t *testing.T) {
	for _, tt := range []struct {
		qty   float64
		unit  string
		value float64
		base  string
		ok    bool
	}{
		{1, "tbsp", 15, "ml", true},
		{2, "Cups", 480, "ml", true},
		{1.5, "kg", 1500, "g", true},
		{1, "fl oz", 30, "ml", true},
		{1, "clove", 0, "", false},
		{1, "", 0, "", false},
	} {
		value, base, ok := ToMetric(tt.qty, tt.unit)
		if value != tt.value || base != tt.base || ok != tt.ok {
			t.Errorf("ToMetric(%v, %q) = %v, %q, %v", tt.qty, tt.unit, value, base, ok)
		}
	}
}

func TestCountUnitForms(t *testing.T) {
	for in, want := range map[string][2]string{
		"clove": {"clove", "cloves"}, "Cloves": {"clove", "cloves"},
		"bunches": {"bunch", "bunches"}, "pinch": {"pinch", "pinches"},
		"onion": {"", ""},
	} {
		if got := [2]string{CountSingular(in), CountPlural(in)}; got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}
