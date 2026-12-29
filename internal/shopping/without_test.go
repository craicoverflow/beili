package shopping

import (
	"reflect"
	"testing"
)

func TestListWithout(t *testing.T) {
	list := List{
		Items:                   []Item{{Name: "Onions"}, {Name: "Garlic"}, {Name: "Salt"}},
		MealsWithoutIngredients: []string{"Takeaway"},
	}

	got, unknown := list.Without([]string{" onion ", "SALT", "salt", "Milk", ""})
	want := List{Items: []Item{{Name: "Garlic"}}, MealsWithoutIngredients: []string{"Takeaway"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("list = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(unknown, []string{"Milk", ""}) {
		t.Errorf("unknown = %q", unknown)
	}
	if len(list.Items) != 3 || list.Items[0].Name != "Onions" {
		t.Errorf("original changed: %+v", list.Items)
	}

	got, unknown = list.Without(nil)
	if !reflect.DeepEqual(got, list) || unknown != nil {
		t.Errorf("Without(nil) = %+v, %q", got, unknown)
	}
}
