package shopping

// Without returns the list with the named ingredients left out, matching names
// by Key, and the names that match none of its items.
func (l List) Without(names []string) (List, []string) {
	planned := map[string]bool{}
	for _, item := range l.Items {
		planned[Key(item.Name)] = true
	}
	excluded := map[string]bool{}
	var unknown []string
	for _, name := range names {
		key := Key(name)
		if !planned[key] {
			unknown = append(unknown, name)
		}
		excluded[key] = true
	}

	out := List{MealsWithoutIngredients: l.MealsWithoutIngredients}
	for _, item := range l.Items {
		if !excluded[Key(item.Name)] {
			out.Items = append(out.Items, item)
		}
	}
	return out, unknown
}
