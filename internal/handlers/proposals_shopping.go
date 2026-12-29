package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/shopping"
	"github.com/craicoverflow/beili/internal/templates/proposals"
)

var (
	errListNotSetUp = errors.New("OurGroceries is not set up")
	errListRead     = errors.New("read OurGroceries list")
)

// currentShopping is what a shopping proposal asks for as things stand now.
type currentShopping struct {
	list  shopping.List // from the plan and recipes, less the exclusions
	lines []shopping.Compared
}

// currentShopping works a proposal out from the plan, the recipes and the
// OurGroceries list. Showing and approving a proposal both go through it. With
// errListNotSetUp or errListRead the list is still set, but there are no lines.
func (h *ProposalsHandler) currentShopping(ctx context.Context, payload models.ShoppingProposalPayload) (currentShopping, error) {
	var now currentShopping
	start, end, err := shoppingDates(payload)
	if err != nil {
		return now, err
	}
	list, err := shopping.ForRange(ctx, h.planStore, h.mealStore, start, end)
	if err != nil {
		return now, err
	}
	// An exclusion that no longer matches anything planned does not matter.
	now.list, _ = list.Without(payload.Exclude)

	if h.ogClient == nil || !h.cfg.OurGroceriesConfigured() {
		return now, errListNotSetUp
	}
	onList, err := h.ogClient.GetList(ctx, h.cfg.OurGroceriesListID)
	if err != nil {
		return now, fmt.Errorf("%w: %w", errListRead, err)
	}
	now.lines = shopping.Compare(now.list.Items, onList)
	return now, nil
}

func (h *ProposalsHandler) reviewShopping(w http.ResponseWriter, r *http.Request, p models.Proposal) {
	payload, err := p.ShoppingPayload()
	if err == nil {
		_, _, err = shoppingDates(*payload)
	}
	if err != nil {
		slog.Error("read shopping proposal", "id", p.ID, "err", err)
		h.renderReview(w, r, http.StatusOK, proposals.UnreadableShopping(p.ID, h.cfg.BasePath))
		return
	}

	data := proposals.ShoppingData{ID: p.ID, DateRange: shoppingName(p), Excluded: payload.Exclude}
	now, err := h.currentShopping(r.Context(), *payload)
	// These answer 200, as HTMX does not swap in an error response.
	switch {
	case errors.Is(err, errListNotSetUp):
		data.ListProblem = "OurGroceries is not set up, so there is nothing to compare the plan with."
	case errors.Is(err, errListRead):
		slog.Error("review shopping proposal", "id", p.ID, "err", err)
		data.ListProblem = "The OurGroceries list could not be read."
	case err != nil:
		respondError(w, r, http.StatusInternalServerError, "failed to work out the shopping list", "id", p.ID, "err", err)
		return
	}
	data.MealsWithoutIngredients = now.list.MealsWithoutIngredients
	data.PlanChanged = planChanged(payload.Items, now.list.Items)
	data.Lines = now.lines
	h.renderReview(w, r, http.StatusOK, proposals.ShoppingReview(data, h.cfg.BasePath))
}

// planChanged reports whether the combined list differs from the one stored
// with the proposal, in any order.
func planChanged(stored []models.ShoppingProposalItem, now []shopping.Item) bool {
	// An amount's units are written in the order the plan first uses them.
	units := func(amount string) string {
		parts := strings.Split(amount, " + ")
		slices.Sort(parts)
		return strings.Join(parts, " + ")
	}
	if len(stored) != len(now) {
		return true
	}
	needed := map[string]string{}
	for _, item := range stored {
		needed[shopping.Key(item.Name)] = units(item.Needed)
	}
	for _, item := range now {
		was, ok := needed[shopping.Key(item.Name)]
		if !ok || was != units(item.Needed.String()) {
			return true
		}
	}
	return false
}

func shoppingDates(payload models.ShoppingProposalPayload) (start, end time.Time, err error) {
	if start, err = time.Parse(time.DateOnly, payload.StartDate); err != nil {
		return start, end, fmt.Errorf("start date: %w", err)
	}
	if end, err = time.Parse(time.DateOnly, payload.EndDate); err != nil {
		return start, end, fmt.Errorf("end date: %w", err)
	}
	return start, end, nil
}

// dateRange writes a shopping proposal's days, such as "29 Dec – 4 Jan".
func dateRange(p models.Proposal) (string, error) {
	payload, err := p.ShoppingPayload()
	if err != nil {
		return "", err
	}
	start, end, err := shoppingDates(*payload)
	if err != nil {
		return "", err
	}
	return start.Format("2 Jan") + " – " + end.Format("2 Jan"), nil
}
