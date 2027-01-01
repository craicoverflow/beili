package cooking

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseIngredient(t *testing.T) {
	tests := []struct {
		line string
		want Ingredient
	}{
		{"500 g carrots, sliced", Ingredient{Amount: "500 g", Name: "Carrots", Prep: "sliced"}},
		{"3 carrots", Ingredient{Amount: "3", Name: "Carrots"}},
		{"2 cloves garlic, peeled and crushed", Ingredient{Amount: "2 cloves", Name: "Garlic", Prep: "peeled and crushed"}},
		{"Salt, to taste", Ingredient{Name: "Salt", Prep: "to taste"}},
		{"75 g cheddar, mature, grated", Ingredient{Amount: "75 g", Name: "Cheddar", Prep: "mature, grated"}},
		{"2 cans (400 g) chopped tomatoes", Ingredient{Amount: "2 cans (400 g)", Name: "Chopped tomatoes"}},
		{"1 bunch of parsley (chopped)", Ingredient{Amount: "1 bunch", Name: "Parsley", Prep: "chopped"}},
		{"75 g crème fraîche", Ingredient{Amount: "75 g", Name: "Crème fraîche"}},
		{"1½ onions, diced", Ingredient{Amount: "1½", Name: "Onions", Prep: "diced"}},
		{"(optional) salt", Ingredient{Name: "(optional) salt"}},
		{"", Ingredient{}},
	}
	for _, tt := range tests {
		if got := parseIngredient(tt.line); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseIngredient(%q) = %+v, want %+v", tt.line, got, tt.want)
		}
	}
}

// mentions lists what is tappable in a step as "text=name+name".
func mentions(r Recipe, step int) []string {
	out := []string{}
	for _, s := range r.Steps[step].Segments {
		if len(s.Ingredients) == 0 {
			continue
		}
		var names []string
		for _, i := range s.Ingredients {
			names = append(names, r.Ingredients[i].Name)
		}
		out = append(out, s.Text+"="+strings.Join(names, "+"))
	}
	return out
}

func TestIngredientMentions(t *testing.T) {
	tests := []struct {
		name        string
		ingredients []string
		step        string
		want        []string
	}{
		{"plural and singular", []string{"3 carrots, sliced", "1 onion"}, "Add the carrot and onions.",
			[]string{"carrot=Carrots", "onions=Onion"}},
		{"case and accents", []string{"75 g crème fraîche"}, "Creme fraiche goes in last.", []string{"Creme fraiche=Crème fraîche"}},
		{"head word", []string{"1 red onion", "30 ml olive oil"}, "Fry the onion in the oil.",
			[]string{"onion=Red onion", "oil=Olive oil"}},
		{"cut of meat", []string{"8 chicken thighs", "500 ml chicken stock"}, "Brown the chicken, then add the stock.",
			[]string{"chicken=Chicken thighs", "stock=Chicken stock"}},
		{"longest phrase wins", []string{"800 g chopped tomatoes", "45 ml tomato purée"}, "Add the tomatoes and tomato puree.",
			[]string{"tomatoes=Chopped tomatoes", "tomato puree=Tomato purée"}},
		{"exact beats partial", []string{"50 g butter", "30 ml peanut butter"}, "Melt the butter.", []string{"butter=Butter"}},
		{"ambiguous shows all", []string{"15 ml olive oil", "100 ml vegetable oil"}, "Heat the oil.",
			[]string{"oil=Olive oil+Vegetable oil"}},
		{"listed twice", []string{"0.5 lemon, juice only", "0.5 lemon, zested"}, "Add the lemon juice.", []string{"lemon=Lemon+Lemon"}},
		{"product is not its source", []string{"5 ml garlic powder", "400 ml coconut milk"}, "Crush garlic over the coconut.", []string{}},
		{"source is not its product", []string{"2 cloves garlic", "500 g beef mince"}, "Add garlic powder and beef stock.", []string{}},
		{"two in one line", []string{"Salt and black pepper, to taste"}, "Season with salt and pepper.",
			[]string{"salt=Salt and black pepper", "pepper=Salt and black pepper"}},
		{"either stock", []string{"1 l vegetable or chicken stock"}, "When the vegetables are tender pour in the stock.",
			[]string{"stock=Vegetable or chicken stock"}},
		{"salt and pepper is not a red pepper", []string{"1 red pepper, sliced"}, "Add the red pepper, salt and pepper.",
			[]string{"red pepper=Red pepper"}},
		{"descriptors alone", []string{"1 red onion", "350 g minute steak", "15 ml soy sauce"},
			"Cook for a few minutes until red, then make the sauce.", []string{}},
		{"oven sheet is not pasta", []string{"12 lasagne sheets"}, "Line a baking sheet.", []string{}},
		{"the dish is not its leaves", []string{"10 curry leaves", "400 g fish pie mix"}, "Ladle the curry into pie dishes.", []string{}},
		{"garlic cloves are not the spice", []string{"2.5 ml ground cloves", "2 cloves garlic"}, "Crush the garlic cloves, then add the cloves.",
			[]string{"garlic=Garlic", "cloves=Ground cloves"}},
		{"family", []string{"75 g parmesan, grated", "250 g orzo"}, "Stir the cheese into the pasta.",
			[]string{"cheese=Parmesan", "pasta=Orzo"}},
		{"leaves", []string{"2 bay leaves"}, "Remove the bay leaf.", []string{"bay leaf=Bay leaves"}},
		{"part of a word", []string{"1 egg", "50 g rice"}, "Slice the eggplant at the right price.", []string{}},
		{"punctuation separates", []string{"2 cloves garlic", "50 g butter"}, "Add garlic, butter.", []string{"garlic=Garlic", "butter=Butter"}},
		{"hyphens", []string{"170 g sun-dried tomatoes"}, "Add the sun-dried tomatoes.", []string{"sun-dried tomatoes=Sun-dried tomatoes"}},
		{"no ingredients", nil, "Boil the kettle.", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mentions(Prepare(tt.ingredients, []string{tt.step}), 0)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTimers(t *testing.T) {
	type timer struct {
		text    string
		seconds int
	}
	tests := []struct {
		step string
		want []timer
	}{
		{"Cook for 10 minutes.", []timer{{"10 minutes", 600}}},
		{"Grill for 4–5 minutes each side.", []timer{{"4–5 minutes", 240}}},
		{"Fry for 3 to 4 mins", []timer{{"3 to 4 mins", 180}}},
		{"Simmer for 1–1.5 hours", []timer{{"1–1.5 hours", 3600}}},
		{"Bake 1 hour 30 minutes.", []timer{{"1 hour 30 minutes", 5400}}},
		{"Bake 1 hour and 15 mins.", []timer{{"1 hour and 15 mins", 4500}}},
		{"Leave for 1½ hours", []timer{{"1½ hours", 5400}}},
		{"Rest for half an hour.", []timer{{"half an hour", 1800}}},
		{"Stir for one minute, then another minute.", []timer{{"one minute", 60}, {"another minute", 60}}},
		{"Toast 30 to 60 seconds.", []timer{{"30 to 60 seconds", 30}}},
		{"Needs a 30-minute rest.", []timer{{"30-minute", 1800}}},
		{"For about 50 minutes to 1 hour.", []timer{{"50 minutes", 3000}, {"1 hour", 3600}}},
		{"Boil 5mins", []timer{{"5mins", 300}}},
		{"Soak for 48 hours.", nil},
		{"Keeps 2-3 days. Heat to 200C. Add 10 minced cloves and a few minutes later stir.", nil},
	}
	for _, tt := range tests {
		var got []timer
		for _, s := range Prepare(nil, []string{tt.step}).Steps[0].Segments {
			if s.Timer != nil {
				got = append(got, timer{s.Text, s.Timer.Seconds})
			}
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q: got %v, want %v", tt.step, got, tt.want)
		}
	}
}

func TestPrepareLinksStepsAndKeepsText(t *testing.T) {
	steps := []string{"Chop the carrots.", "  ", "Don&#39;t rush: fry carrots for 5 minutes with the crème fraîche. Carrots!"}
	r := Prepare([]string{"3 carrots", "75 g crème fraîche", "1 leek"}, steps)

	if len(r.Steps) != 2 {
		t.Fatalf("got %d steps, want the blank one dropped", len(r.Steps))
	}
	var text strings.Builder
	for _, s := range r.Steps[1].Segments {
		text.WriteString(s.Text)
	}
	if want := "Don't rush: fry carrots for 5 minutes with the crème fraîche. Carrots!"; text.String() != want {
		t.Errorf("segments join to %q, want %q", text.String(), want)
	}
	if got, want := r.Steps[1].Ingredients, []int{0, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("step ingredients = %v, want %v", got, want)
	}
	if got, want := r.Ingredients[0].Steps, []int{0, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("carrot steps = %v, want %v", got, want)
	}
	if r.Ingredients[2].Steps != nil {
		t.Errorf("leek steps = %v, want none", r.Ingredients[2].Steps)
	}
}
