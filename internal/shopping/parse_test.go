package shopping

import (
	"reflect"
	"testing"
)

func TestParseLine(t *testing.T) {
	q := func(unit string, v float64) Amount { return Amount{{Unit: unit, Value: v}} }
	tests := []struct {
		in     string
		name   string
		amount Amount
	}{
		// amounts, units and names
		{"625g mushrooms", "Mushrooms", q("g", 625)},
		{"500 g carrots, sliced", "Carrots", q("g", 500)},
		{"  500g  butter  ", "Butter", q("g", 500)},
		{"240 ml milk", "Milk", q("ml", 240)},
		{"7.5 ml baking powder", "Baking powder", q("ml", 7.5)},
		{"1.2 kg flour", "Flour", q("g", 1200)},
		{"2 L stock", "Stock", q("ml", 2000)},
		{"1 tbsp olive oil", "Olive oil", q("ml", 15)},
		{"2 tsp. cumin", "Cumin", q("ml", 10)},
		{"2 cups flour", "Flour", q("ml", 480)},
		{"8 oz butter", "Butter", q("g", 224)},
		{"1 lb mince", "Mince", q("g", 454)},
		{"2 fl oz cream", "Cream", q("ml", 60)},
		{"200 g feta (optional)", "Feta", q("g", 200)},
		{"2 onions, diced", "Onions", q("", 2)},
		{"3 carrots", "Carrots", q("", 3)},
		{"1 egg", "Egg", q("", 1)},
		{"2 cloves garlic, crushed", "Garlic", q("clove", 2)},
		{"1 bunch of parsley", "Parsley", q("bunch", 1)},
		{"2 tins tomatoes", "Tomatoes", q("tin", 2)},
		{"2 cans tomatoes", "Tomatoes", q("can", 2)},

		// words that only start like a unit or container
		{"2 cantaloupes", "Cantaloupes", q("", 2)},
		{"3 garlic bulbs", "Garlic bulbs", q("", 3)},
		{"2 gâteaux", "Gâteaux", q("", 2)},
		{"200 g potatoes", "Potatoes", q("g", 200)},
		{"200 g cannellini beans", "Cannellini beans", q("g", 200)},
		{"100 g packed brown sugar", "Packed brown sugar", q("g", 100)},

		// a bracket directly after the unit
		{"2 cans (400 g) tomatoes", "Tomatoes", q("can", 2)},
		{"400g (14oz) can tomatoes", "Tomatoes", q("400g can", 1)},
		{"400 g can (drained) chickpeas", "Chickpeas", q("400g can", 1)},

		// numbers
		{"1/2 lemon", "Lemon", q("", 0.5)},
		{"1 1/2 cups milk", "Milk", q("ml", 360)},
		{"½ lemon", "Lemon", q("", 0.5)},
		{"¼ tsp salt", "Salt", q("ml", 1.25)},
		{"2½ onions", "Onions", q("", 2.5)},
		{"2 ½ onions", "Onions", q("", 2.5)},
		{"¾ cup rice", "Rice", q("ml", 180)},
		{"10 or 11 tomatoes", "Tomatoes", q("", 11)},
		{"4-5 potatoes", "Potatoes", q("", 5)},
		{"4–5 potatoes", "Potatoes", q("", 5)},
		{"4 to 5 potatoes", "Potatoes", q("", 5)},
		{"900-1.1 kg potatoes", "Potatoes", q("g", 1100)},

		// packages
		{"400 g can tomatoes", "Tomatoes", q("400g can", 1)},
		{"400g cans of tomatoes", "Tomatoes", q("400g can", 1)},
		{"0.4 kg tin tomatoes", "Tomatoes", q("400g tin", 1)},
		{"2 x 400 g can tomatoes", "Tomatoes", q("400g can", 2)},
		{"2x400g cans tomatoes", "Tomatoes", q("400g can", 2)},
		{"2 × 400 g tins tomatoes", "Tomatoes", q("400g tin", 2)},
		{"½ x 400 g can tomatoes", "Tomatoes", q("400g can", 0.5)},
		{"1½ x 400 g can tomatoes", "Tomatoes", q("400g can", 1.5)},
		{"1 kg bags potatoes", "Potatoes", q("1kg bag", 1)},
		{"2 x 250 ml cartons passata", "Passata", q("250ml carton", 2)},
		{"2 x 200g chicken breasts", "Chicken breasts", q("g", 400)},
		{"2 x eggs", "Eggs", q("", 2)},

		// no readable amount, or no name
		{"Salt, to taste", "Salt", nil},
		{"a pinch of pepper", "A pinch of pepper", nil},
		{"Olive oil", "Olive oil", nil},
		{"7up", "7up", nil},
		{"7-up", "7-up", nil},
		{"(optional) salt", "(optional) salt", nil},
		{"1,000 g flour", "1,000 g flour", nil},
		{"1/0 eggs", "1/0 eggs", nil},
		{"0 eggs", "0 eggs", nil},
		{"2", "2", nil},
		{"500 g", "500 g", nil},
		{"2 cloves, crushed", "2 cloves, crushed", nil},
		{"", "", nil},
	}
	for _, tt := range tests {
		name, amount := ParseLine(tt.in)
		if name != tt.name || !reflect.DeepEqual(amount, tt.amount) {
			t.Errorf("ParseLine(%q) = %q, %v; want %q, %v", tt.in, name, amount, tt.name, tt.amount)
		}
	}
}

func TestParseLineEveryFractionGlyph(t *testing.T) {
	for glyph, want := range map[string]float64{
		"¼": 0.25, "½": 0.5, "¾": 0.75, "⅓": 1.0 / 3, "⅔": 2.0 / 3,
		"⅛": 0.125, "⅜": 0.375, "⅝": 0.625, "⅞": 0.875,
	} {
		for in, v := range map[string]float64{glyph + " lemon": want, "1" + glyph + " lemon": 1 + want} {
			_, a := ParseLine(in)
			if len(a) != 1 || a[0].Value-v > 1e-5 || v-a[0].Value > 1e-5 {
				t.Errorf("ParseLine(%q) amount = %v, want %v", in, a, v)
			}
		}
	}
}

func TestParseAmount(t *testing.T) {
	tests := []struct {
		in   string
		want Amount
		ok   bool
	}{
		{"5", Amount{{"", 5}}, true},
		{"625g", Amount{{"g", 625}}, true},
		{"2 cloves + 10g", Amount{{"clove", 2}, {"g", 10}}, true},
		{"10g + 1 clove + 1 kg", Amount{{"g", 1010}, {"clove", 1}}, true},
		{"2 x 400g can", Amount{{"400g can", 2}}, true},
		{"400 g can", Amount{{"400g can", 1}}, true},
		{"", nil, false},
		{"optional", nil, false},
		{"2 large", nil, false},
		{"2 cloves (optional)", nil, false},
		{"2 + some", nil, false},
		{"2 +", nil, false},
	}
	for _, tt := range tests {
		got, ok := ParseAmount(tt.in)
		if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseAmount(%q) = %v, %v; want %v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestParseLineFractionsAddUpAfterConversion(t *testing.T) {
	_, a := ParseLine("⅔ l stock")
	var total Amount
	for range 6 {
		total = total.add(a[0])
	}
	if got := total.String(); got != "4l" {
		t.Errorf("6 x %v = %q, want 4l", a, got)
	}
}
