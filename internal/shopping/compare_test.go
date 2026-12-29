package shopping

import (
	"reflect"
	"testing"

	"github.com/craicoverflow/beili/internal/ourgroceries"
)

func line(value string) ourgroceries.ListItem { return ourgroceries.ListItem{Value: value} }

func TestCompareReadListLine(t *testing.T) {
	tests := []struct {
		name       string
		item       ourgroceries.ListItem
		wantName   string
		wantAmount Amount
	}{
		{"trailing bracket", line("Onions (2)"), "Onions", Amount{{"", 2}}},
		{"several units", line("Garlic (2 cloves + 10g)"), "Garlic", Amount{{"clove", 2}, {"g", 10}}},
		{"package", line("Tomatoes (2 x 400g can)"), "Tomatoes", Amount{{"400g can", 2}}},
		{"leading amount", line("2 onions"), "Onions", Amount{{"", 2}}},
		{"note", ourgroceries.ListItem{Value: "Flour", Note: "625g"}, "Flour", Amount{{"g", 625}}},
		{"bracket before leading amount", line("2 onions (3)"), "2 onions", Amount{{"", 3}}},
		{"bracket before note", ourgroceries.ListItem{Value: "Flour (1kg)", Note: "625g"}, "Flour", Amount{{"g", 1000}}},
		{"leading amount before note", ourgroceries.ListItem{Value: "2 onions", Note: "625g"}, "Onions", Amount{{"", 2}}},
		{"unreadable bracket, leading amount", line("2 onions (red)"), "Onions", Amount{{"", 2}}},
		{"unreadable bracket, note", ourgroceries.ListItem{Value: "Flour (plain)", Note: "625g"}, "Flour", Amount{{"g", 625}}},
		{"unreadable note", ourgroceries.ListItem{Value: "Flour", Note: "for Sunday"}, "Flour", nil},
		{"no amount", line("Onions"), "Onions", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, amount := ReadListLine(tt.item)
			if name != tt.wantName || !reflect.DeepEqual(amount, tt.wantAmount) {
				t.Errorf("ReadListLine(%+v) = %q, %v; want %q, %v", tt.item, name, amount, tt.wantName, tt.wantAmount)
			}
		})
	}
}

func TestCompareListTotals(t *testing.T) {
	got := ListTotals([]ourgroceries.ListItem{
		line("Onions (2)"),
		line("3 onion"),
		line("ONIONS"),
		{Value: "Onions (7)", CrossedOff: true},
		{Value: "Garlic", Note: "10g"},
		line("Garlic (2 cloves)"),
		{Value: "Milk", CrossedOff: true},
	})
	want := map[string]ListTotal{
		Key("onion"):  {Amount: Amount{{"", 5}}, Unreadable: true},
		Key("garlic"): {Amount: Amount{{"g", 10}, {"clove", 2}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ListTotals = %+v; want %+v", got, want)
	}
}

func TestCompareStatus(t *testing.T) {
	onions := Amount{{"", 5}}
	garlic := Amount{{"clove", 2}, {"g", 10}}
	tests := []struct {
		name       string
		ingredient string
		needed     Amount
		list       []ourgroceries.ListItem
		wantStatus Status
		wantToAdd  Amount
		wantOnList Amount
	}{
		{"nothing on the list", "Onions", onions, nil, StatusAdd, onions, nil},
		{"only line crossed off", "Onions", onions,
			[]ourgroceries.ListItem{{Value: "Onions (5)", CrossedOff: true}}, StatusAdd, onions, nil},
		{"not enough", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions (2)")}, StatusTopUp, Amount{{"", 3}}, Amount{{"", 2}}},
		{"two lines add up", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions (2)"), line("Onions (3)")}, StatusCovered, nil, onions},
		{"more than enough", "Onions", onions,
			[]ourgroceries.ListItem{line("8 onions")}, StatusCovered, nil, Amount{{"", 8}}},
		{"no readable amount", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions")}, StatusCheck, onions, nil},
		{"unreadable line beside enough", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions"), line("Onions (5)")}, StatusCovered, nil, onions},
		{"unreadable line beside too little", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions"), line("Onions (2)")}, StatusCheck, Amount{{"", 3}}, Amount{{"", 2}}},
		{"unit missing", "Garlic", garlic,
			[]ourgroceries.ListItem{line("Garlic (2 cloves)")}, StatusCheck, Amount{{"g", 10}}, Amount{{"clove", 2}}},
		{"every unit short", "Garlic", garlic,
			[]ourgroceries.ListItem{line("Garlic (1 clove + 4g)")}, StatusTopUp,
			Amount{{"clove", 1}, {"g", 6}}, Amount{{"clove", 1}, {"g", 4}}},
		{"one unit short", "Garlic", garlic,
			[]ourgroceries.ListItem{line("Garlic (3 cloves + 4g)")}, StatusTopUp,
			Amount{{"g", 6}}, Amount{{"clove", 3}, {"g", 4}}},
		{"can is not tin", "Tomatoes", Amount{{"can", 1}},
			[]ourgroceries.ListItem{line("Tomatoes (1 tin)")}, StatusCheck, Amount{{"can", 1}}, Amount{{"tin", 1}}},
		{"sized can is not can", "Tomatoes", Amount{{"400g can", 1}},
			[]ourgroceries.ListItem{line("Tomatoes (1 can)")}, StatusCheck, Amount{{"400g can", 1}}, Amount{{"can", 1}}},
		{"difference is rounded up", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions (1.5)")}, StatusTopUp, Amount{{"", 4}}, Amount{{"", 1.5}}},
		{"difference within 0.001", "Onions", onions,
			[]ourgroceries.ListItem{line("Onions (4.999)")}, StatusCovered, nil, Amount{{"", 4.999}}},
		{"no amount needed, not on list", "Salt", nil, nil, StatusAdd, nil, nil},
		{"no amount needed, on list", "Salt", nil,
			[]ourgroceries.ListItem{line("Salt")}, StatusCovered, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := Item{Name: tt.ingredient, Needed: tt.needed}
			got := Compare([]Item{item}, tt.list)
			want := []Compared{{Item: item, OnList: tt.wantOnList, ToAdd: tt.wantToAdd, Status: tt.wantStatus}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Compare = %+v; want %+v", got, want)
			}
			if tt.wantStatus == StatusCovered {
				return
			}
			// Writing what is to be added must cover the ingredient.
			list := append(tt.list, line(Format(item.Name, got[0].ToAdd)))
			if again := Compare([]Item{item}, list); again[0].Status != StatusCovered {
				t.Errorf("after adding %q: %+v; want covered", Format(item.Name, got[0].ToAdd), again[0])
			}
		})
	}
}

func TestCompareKeepsOrder(t *testing.T) {
	got := Compare([]Item{{Name: "Salt"}, {Name: "Eggs"}, {Name: "Milk"}},
		[]ourgroceries.ListItem{line("egg")})
	var names []string
	for _, c := range got {
		names = append(names, c.Item.Name+" "+string(c.Status))
	}
	want := []string{"Salt add", "Eggs covered", "Milk add"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("Compare = %v; want %v", names, want)
	}
}
