package handlers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/shopping"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/proposals"
)

var (
	errListNotSetUp = errors.New("OurGroceries is not set up")
	errListRead     = errors.New("read OurGroceries list")
)

// currentShopping is what a shopping proposal asks for as things stand now.
type currentShopping struct {
	list   shopping.List // from the plan and recipes, less the exclusions
	onList []ourgroceries.ListItem
	lines  []shopping.Compared // list set against onList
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
	now.onList, now.lines = onList, shopping.Compare(now.list.Items, onList)
	return now, nil
}

// readShopping reads what a shopping proposal asks for.
func readShopping(p models.Proposal) (*models.ShoppingProposalPayload, error) {
	payload, err := p.ShoppingPayload()
	if err != nil {
		return nil, err
	}
	if _, _, err := shoppingDates(*payload); err != nil {
		return nil, err
	}
	return payload, nil
}

func (h *ProposalsHandler) reviewShopping(w http.ResponseWriter, r *http.Request, p models.Proposal) {
	payload, err := readShopping(p)
	if err != nil {
		h.unreadableShopping(p.ID, err)(w, r)
		return
	}
	// The count is read before the list, so a send between the two leaves this
	// page out of date and unable to repeat it.
	sends := h.sendCount(p.ID)
	now, err := h.currentShopping(r.Context(), *payload)
	h.shoppingPage(p, *payload, sends, now, err, "")(w, r)
}

func (h *ProposalsHandler) sendCount(id string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sends[id]
}

func (h *ProposalsHandler) unreadableShopping(id string, err error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slog.Error("read shopping proposal", "id", id, "err", err)
		h.renderReview(w, r, http.StatusOK, proposals.UnreadableShopping(id, h.cfg.BasePath))
	}
}

// shoppingPage answers with a proposal's page, built from what currentShopping
// returned. Its form carries sends, the send count. notice says what an approval
// did or did not do. Every page answers 200, as HTMX does not swap in an error
// response.
func (h *ProposalsHandler) shoppingPage(p models.Proposal, payload models.ShoppingProposalPayload,
	sends int, now currentShopping, err error, notice string,
) http.HandlerFunc {
	data := proposals.ShoppingData{
		ID:                      p.ID,
		Sends:                   sends,
		DateRange:               shoppingName(p),
		Excluded:                payload.Exclude,
		MealsWithoutIngredients: now.list.MealsWithoutIngredients,
		PlanChanged:             planChanged(payload.Items, now.list.Items),
		Notice:                  notice,
		Lines:                   now.lines,
	}
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case errors.Is(err, errListNotSetUp):
			data.ListProblem = "OurGroceries is not set up, so there is nothing to compare the plan with."
		case errors.Is(err, errListRead):
			slog.Error("read list for shopping proposal", "id", p.ID, "err", err)
			data.ListProblem = "The OurGroceries list could not be read."
		case err != nil:
			respondError(w, r, http.StatusInternalServerError, "failed to work out the shopping list", "id", p.ID, "err", err)
			return
		}
		h.renderReview(w, r, http.StatusOK, proposals.ShoppingReview(data, h.cfg.BasePath))
	}
}

// HandleShoppingApprove sends the ticked items of a shopping proposal to
// OurGroceries.
// POST /proposals/{id}/shopping
func (h *ProposalsHandler) HandleShoppingApprove(w http.ResponseWriter, r *http.Request) {
	// The form is read before the lock is taken and the answer written after it
	// is released, so a slow browser holds up no other approval.
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		respondError(w, r, http.StatusBadRequest, "bad request")
		return
	}
	h.approveShopping(r.Context(), chi.URLParam(r, "id"), r.PostForm)(w, r)
}

// approveShopping does the approval and returns the answer to give.
func (h *ProposalsHandler) approveShopping(ctx context.Context, id string, form url.Values) http.HandlerFunc {
	h.mu.Lock()
	defer h.mu.Unlock()

	p, err := h.proposalStore.GetByID(ctx, id)
	switch {
	case errors.Is(err, store.ErrProposalNotFound):
		return h.redirect("/proposals")
	case err != nil:
		return func(w http.ResponseWriter, r *http.Request) {
			respondError(w, r, http.StatusInternalServerError, "failed to load proposal", "id", id, "err", err)
		}
	case p.Kind != models.ProposalKindShopping:
		return func(w http.ResponseWriter, r *http.Request) { respondNotFound(w, r, h.cfg.BasePath) }
	}
	payload, err := readShopping(*p)
	if err != nil {
		return h.unreadableShopping(id, err)
	}

	sends := h.sends[id]
	now, err := h.currentShopping(ctx, *payload)
	refuse := func(notice string) http.HandlerFunc {
		return h.shoppingPage(*p, *payload, sends, now, err, notice)
	}
	ticked := form["item"]
	switch shown, convErr := strconv.Atoi(form.Get("sends")); {
	case convErr != nil || shown != sends:
		return refuse("Nothing was sent. An earlier approval may already have added these items, " +
			"so check OurGroceries before approving again.")
	case len(ticked) == 0:
		return refuse("Nothing was sent. Tick at least one item, or discard the suggestion.")
	case err != nil:
		return refuse("")
	}
	lines, ok := tickedLines(now.lines, ticked)
	if !ok {
		return refuse("Nothing was sent: the items or amounts have changed since the page was shown. " +
			"Check them and approve again.")
	}

	// Counted before the send, so no page rendered until now can send again.
	sends++
	h.sends[id] = sends
	// A browser that goes away from here on must not stop the list being read
	// back, or the proposal being removed.
	ctx = context.WithoutCancel(ctx)
	after, err := h.send(ctx, id, lines)
	var missing []shopping.Compared
	if err != nil {
		// With no list there is no telling what landed.
		missing, now.lines, err = lines, nil, fmt.Errorf("%w: %w", errListRead, err)
	} else {
		missing = unconfirmed(lines, now.onList, after)
		now.onList, now.lines = after, shopping.Compare(now.list.Items, after)
	}
	if len(missing) > 0 {
		names := make([]string, len(missing))
		for i, c := range missing {
			names[i] = shopping.Format(c.Item.Name, c.ToAdd)
		}
		slog.Error("shopping items not confirmed", "id", id, "items", len(missing))
		return h.shoppingPage(*p, *payload, sends, now, err, "Could not confirm that these were added: "+
			strings.Join(names, ", ")+". Check OurGroceries before approving again.")
	}

	if err := h.proposalStore.Delete(ctx, id); err != nil && !errors.Is(err, store.ErrProposalNotFound) {
		// The items are on the list, so this is not a failed add. The count
		// stays, as the proposal does.
		slog.Error("remove approved shopping proposal", "id", id, "err", err)
	} else {
		delete(h.sends, id)
	}
	if !h.cfg.ShoppingList {
		return h.redirect("/proposals")
	}
	return h.redirect("/shopping?view=list")
}

func (h *ProposalsHandler) redirect(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, h.cfg.BasePath+path, http.StatusSeeOther)
	}
}

// tickedLines returns the lines the form's values name, each once and in list
// order. It reports false if any value names something that is no longer to be
// added, or an amount other than the one now to be added.
func tickedLines(lines []shopping.Compared, values []string) ([]shopping.Compared, bool) {
	toAdd := map[string]string{}
	for _, c := range lines {
		if c.Status != shopping.StatusCovered {
			toAdd[shopping.Key(c.Item.Name)] = c.ToAdd.String()
		}
	}
	ticked := map[string]bool{}
	for _, v := range values {
		i := strings.LastIndex(v, "|")
		if i < 0 {
			return nil, false
		}
		if amount, ok := toAdd[v[:i]]; !ok || amount != v[i+1:] {
			return nil, false
		}
		ticked[v[:i]] = true
	}
	var out []shopping.Compared
	for _, c := range lines {
		if ticked[shopping.Key(c.Item.Name)] {
			out = append(out, c)
		}
	}
	return out, true
}

// send adds the lines to the list in one request, then reads the list back. The
// add may have worked even if it reported an error, so it is never repeated:
// only what is read back counts.
func (h *ProposalsHandler) send(ctx context.Context, id string, lines []shopping.Compared) ([]ourgroceries.ListItem, error) {
	items := make([]ourgroceries.Item, len(lines))
	for i, c := range lines {
		items[i] = ourgroceries.Item{Value: shopping.Format(c.Item.Name, c.ToAdd)}
	}
	if err := h.ogClient.AddItems(ctx, h.cfg.OurGroceriesListID, items); err != nil {
		slog.Error("add shopping items to OurGroceries", "id", id, "err", err)
	}
	return h.ogClient.GetList(ctx, h.cfg.OurGroceriesListID)
}

// unconfirmed returns the lines of sent that the list does not show as added,
// going by how it was before and after. A line with an amount needs the total
// to have risen by it in every unit; one without needs another line.
func unconfirmed(sent []shopping.Compared, before, after []ourgroceries.ListItem) []shopping.Compared {
	was, is := shopping.ListTotals(before), shopping.ListTotals(after)
	wasLines, isLines := lineCounts(before), lineCounts(after)
	var out []shopping.Compared
	for _, c := range sent {
		key := shopping.Key(c.Item.Name)
		landed := len(c.ToAdd) > 0 || isLines[key] > wasLines[key]
		for _, q := range c.ToAdd {
			if quantityOf(is[key].Amount, q.Unit)-quantityOf(was[key].Amount, q.Unit) < q.Value-0.001 {
				landed = false
			}
		}
		if !landed {
			out = append(out, c)
		}
	}
	return out
}

// lineCounts is the number of lines not crossed off, keyed like ListTotals.
func lineCounts(onList []ourgroceries.ListItem) map[string]int {
	counts := map[string]int{}
	for _, item := range onList {
		if !item.CrossedOff {
			name, _ := shopping.ReadListLine(item)
			counts[shopping.Key(name)]++
		}
	}
	return counts
}

func quantityOf(a shopping.Amount, unit string) float64 {
	for _, q := range a {
		if q.Unit == unit {
			return q.Value
		}
	}
	return 0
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
