package store

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/craicoverflow/beili/internal/models"
)

// MealHistory says how often and when a recipe was planned, cooked and rated,
// counting all its revisions. Dates are YYYY-MM-DD, nil when there is none.
type MealHistory struct {
	// ID, Name, Category and MealTypes are those of the newest revision.
	ID        string
	Name      string
	Category  models.Category
	MealTypes models.MealTypes

	TimesPlanned int     // days before today, leftovers excluded
	LastPlanned  *string // likewise
	TimesCooked  int
	LastCooked   *string
	LastHad      *string // the later of LastPlanned and LastCooked
	NextPlanned  *string // from today on, leftovers excluded

	AverageRating *float64 // nil when unrated
	RatingCount   int
}

// HistoryFilters narrows and pages History. An empty MealType or Category means
// all.
type HistoryFilters struct {
	MealType string
	Category string
	Limit    int
	Offset   int
}

type familyMember struct {
	id        string
	parentID  sql.NullString
	name      string
	category  models.Category
	mealTypes models.MealTypes
	createdAt time.Time
}

// History returns one MealHistory per recipe family, the longest not had first
// and then those never had. It also reports whether a later offset has more.
func (s *MealStore) History(ctx context.Context, today time.Time, f HistoryFilters) ([]MealHistory, bool, error) {
	members, err := s.familyMembers(ctx)
	if err != nil {
		return nil, false, err
	}

	// A parent that no longer exists counts as no parent.
	hasChild := map[string]bool{}
	for _, m := range members {
		if m.parentID.Valid {
			hasChild[m.parentID.String] = true
		}
	}
	rootOf := func(id string) string {
		for {
			parent := members[id].parentID
			if _, ok := members[parent.String]; !parent.Valid || !ok {
				return id
			}
			id = parent.String
		}
	}

	newest := map[string]familyMember{}
	for id, m := range members {
		if hasChild[id] {
			continue
		}
		root := rootOf(id)
		best, ok := newest[root]
		if !ok || cmp.Or(m.createdAt.Compare(best.createdAt), strings.Compare(m.id, best.id)) > 0 {
			newest[root] = m
		}
	}

	families := make(map[string]*MealHistory, len(newest))
	for root, m := range newest {
		families[root] = &MealHistory{ID: m.id, Name: m.name, Category: m.category, MealTypes: m.mealTypes}
	}
	// family is nil for the id of a deleted recipe.
	family := func(mealID string) *MealHistory {
		if _, ok := members[mealID]; !ok {
			return nil
		}
		return families[rootOf(mealID)]
	}
	if err := s.addPlanned(ctx, today.Format(time.DateOnly), family); err != nil {
		return nil, false, err
	}
	if err := s.addCooked(ctx, family); err != nil {
		return nil, false, err
	}
	if err := s.addRatings(ctx, family); err != nil {
		return nil, false, err
	}

	out := []MealHistory{}
	for _, h := range families {
		if f.Category != "" && f.Category != "all" && string(h.Category) != f.Category {
			continue
		}
		if f.MealType != "" && !slices.Contains(h.MealTypes, models.MealType(f.MealType)) {
			continue
		}
		h.LastHad = later(h.LastPlanned, h.LastCooked)
		out = append(out, *h)
	}
	slices.SortFunc(out, compareHistory)

	start := min(max(f.Offset, 0), len(out))
	end := min(start+max(f.Limit, 0), len(out))
	return out[start:end], end < len(out), nil
}

// compareHistory orders by LastHad, oldest first and never last, then by name.
func compareHistory(a, b MealHistory) int {
	switch {
	case a.LastHad == nil && b.LastHad != nil:
		return 1
	case a.LastHad != nil && b.LastHad == nil:
		return -1
	case a.LastHad != nil:
		if c := strings.Compare(*a.LastHad, *b.LastHad); c != 0 {
			return c
		}
	}
	return cmp.Or(
		strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		strings.Compare(a.ID, b.ID),
	)
}

// later returns the later of two optional YYYY-MM-DD dates.
func later(a, b *string) *string {
	if a == nil || (b != nil && *b > *a) {
		return b
	}
	return a
}

func (s *MealStore) familyMembers(ctx context.Context) (map[string]familyMember, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, parent_meal_id, name, category, meal_types, created_at FROM meals`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	members := map[string]familyMember{}
	for rows.Next() {
		var m familyMember
		if err := rows.Scan(&m.id, &m.parentID, &m.name, &m.category, &m.mealTypes, &m.createdAt); err != nil {
			return nil, err
		}
		members[m.id] = m
	}
	return members, rows.Err()
}

func (s *MealStore) addPlanned(ctx context.Context, today string, family func(string) *MealHistory) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT meal_id,
		       SUM(date < ?),
		       MAX(CASE WHEN date < ? THEN date END),
		       MIN(CASE WHEN date >= ? THEN date END)
		FROM meal_plan
		WHERE meal_id IS NOT NULL AND is_leftover = 0
		GROUP BY meal_id`, today, today, today)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var mealID string
		var times int
		var last, next *string
		if err := rows.Scan(&mealID, &times, &last, &next); err != nil {
			return err
		}
		if h := family(mealID); h != nil {
			h.TimesPlanned += times
			h.LastPlanned = later(h.LastPlanned, last)
			if next != nil && (h.NextPlanned == nil || *next < *h.NextPlanned) {
				h.NextPlanned = next
			}
		}
	}
	return rows.Err()
}

func (s *MealStore) addCooked(ctx context.Context, family func(string) *MealHistory) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT meal_id, COUNT(*), MAX(cooked_on) FROM cooked_log GROUP BY meal_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var mealID, last string
		var times int
		if err := rows.Scan(&mealID, &times, &last); err != nil {
			return err
		}
		if h := family(mealID); h != nil {
			h.TimesCooked += times
			h.LastCooked = later(h.LastCooked, &last)
		}
	}
	return rows.Err()
}

func (s *MealStore) addRatings(ctx context.Context, family func(string) *MealHistory) error {
	rows, err := s.db.QueryContext(ctx,
		`SELECT meal_id, COUNT(*), SUM(rating) FROM meal_ratings GROUP BY meal_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	sums := map[*MealHistory]int{}
	for rows.Next() {
		var mealID string
		var count, sum int
		if err := rows.Scan(&mealID, &count, &sum); err != nil {
			return err
		}
		if h := family(mealID); h != nil {
			h.RatingCount += count
			sums[h] += sum
		}
	}
	for h, sum := range sums {
		average := float64(sum) / float64(h.RatingCount)
		h.AverageRating = &average
	}
	return rows.Err()
}
