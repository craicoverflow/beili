package shopping

import "testing"

func TestKey(t *testing.T) {
	same := [][2]string{
		{"onion", "onions"}, {"tomato", "tomatoes"}, {"berry", "berries"},
		{"olive", "olives"}, {"cheese", "cheeses"}, {"radish", "radishes"},
		{"cookie", "cookies"}, {"Red  Onion", "red onions"},
		{"chilli", "chillis"}, {"chilli", "chillies"}, {"kiwi", "kiwis"},
		{"Onions, diced", "onion"}, {"Feta (optional)", "feta"},
	}
	for _, p := range same {
		if Key(p[0]) != Key(p[1]) {
			t.Errorf("Key(%q) = %q, Key(%q) = %q, want the same", p[0], Key(p[0]), p[1], Key(p[1]))
		}
	}
	different := [][2]string{
		{"red onion", "onion"}, {"onion powder", "onions powder"},
		{"(optional) salt", "(optional) pepper"},
	}
	for _, p := range different {
		if Key(p[0]) == Key(p[1]) {
			t.Errorf("Key(%q) == Key(%q) = %q, want different", p[0], p[1], Key(p[0]))
		}
	}
	if Key("(optional) salt") == "" {
		t.Error("a name that starts with a bracket has no key")
	}
	for _, w := range []string{"hummus", "asparagus", "swiss"} {
		if got := Key(w); got != w {
			t.Errorf("Key(%q) = %q, want it unchanged", w, got)
		}
	}
}
