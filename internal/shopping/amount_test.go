package shopping

import (
	"reflect"
	"testing"
)

func TestAmountString(t *testing.T) {
	tests := []struct {
		in   Amount
		want string
	}{
		{Amount{{"g", 500}}, "500g"},
		{Amount{{"ml", 240}}, "240ml"},
		{Amount{{"ml", 7.5}}, "8ml"},
		{Amount{{"g", 7.0009}}, "7g"},
		{Amount{{"g", 7.002}}, "8g"},
		{Amount{{"g", 0.0005}}, "1g"},
		{Amount{{"g", 999.5}}, "1kg"},
		{Amount{{"g", 1040}}, "1.04kg"},
		{Amount{{"g", 1375}}, "1.375kg"},
		{Amount{{"ml", 1500}}, "1.5l"},
		{Amount{{"", 5}}, "5"},
		{Amount{{"", 2.5}}, "3"},
		{Amount{{"clove", 0.5}}, "1 clove"},
		{Amount{{"clove", 1.5}}, "2 cloves"},
		{Amount{{"pinch", 2}}, "2 pinches"},
		{Amount{{"400g can", 1}}, "1 x 400g can"},
		{Amount{{"400g can", 1.5}}, "2 x 400g can"},
		{Amount{{"clove", 2}, {"g", 10}}, "2 cloves + 10g"},
		{Amount{{"g", 0}}, ""},
		{nil, ""},
	}
	for _, tt := range tests {
		if got := tt.in.String(); got != tt.want {
			t.Errorf("%v.String() = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestAmountRoundedRoundsOnce(t *testing.T) {
	a := Amount{{"g", 1374.2}, {"clove", 0.2}, {"ml", 0}}
	want := Amount{{"g", 1375}, {"clove", 1}}
	if got := a.Rounded(); !reflect.DeepEqual(got, want) {
		t.Errorf("Rounded() = %v, want %v", got, want)
	}
	if a[0].Value != 1374.2 {
		t.Errorf("Rounded changed its receiver: %v", a)
	}
}

func TestFormat(t *testing.T) {
	for _, tt := range []struct{ line, want string }{
		{"2½ onions", "Onions (3)"},
		{"400 g can tomatoes", "Tomatoes (1 x 400g can)"},
		{"2 x 400 g cans tomatoes", "Tomatoes (2 x 400g can)"},
		{"1 tbsp olive oil", "Olive oil (15ml)"},
		{"10 or 11 tomatoes", "Tomatoes (11)"},
		{"4-5 potatoes", "Potatoes (5)"},
		{"Salt, to taste", "Salt"},
		{"2", "2"},
	} {
		if got := Format(ParseLine(tt.line)); got != tt.want {
			t.Errorf("Format(ParseLine(%q)) = %q, want %q", tt.line, got, tt.want)
		}
	}
	if got := Format("salt", nil); got != "Salt" {
		t.Errorf("Format(salt, nil) = %q", got)
	}
}

func TestAmountReadsBackUnchanged(t *testing.T) {
	check := func(a Amount) {
		t.Helper()
		got, ok := ParseAmount(a.String())
		if !ok || !reflect.DeepEqual(got, a.Rounded()) {
			t.Fatalf("%v written as %q reads back as %v, %v", a, a.String(), got, ok)
		}
	}
	units := []string{"g", "ml", ""}
	for _, u := range []string{"clove", "can", "tin", "pack", "packet", "slice", "bunch", "handful", "pinch", "stick", "sprig", "stalk", "rasher", "fillet"} {
		units = append(units, u)
	}
	for _, c := range []string{"can", "tin", "pack", "packet", "jar", "bottle", "block", "ball", "bag", "box", "carton", "pot", "tub", "sachet"} {
		for _, size := range []string{"0.5g", "7.5ml", "400g", "1.0005kg", "1.5l"} {
			units = append(units, size+" "+c)
		}
	}
	for _, u := range units {
		for _, v := range []float64{0.5, 1, 2, 2.5, 1001} {
			check(Amount{{u, v}})
		}
	}
	for v := 1; v <= 20000; v++ {
		check(Amount{{"g", float64(v)}})
		check(Amount{{"ml", float64(v)}})
	}
	check(Amount{{"clove", 2}, {"g", 1375}, {"", 3}, {"400g can", 2}})
}
