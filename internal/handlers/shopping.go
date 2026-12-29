package handlers

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/auth"
	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/shopping"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/layout"
	tmplplan "github.com/craicoverflow/beili/internal/templates/plan"
)

// ShoppingHandler serves the weekly shopping list.
type ShoppingHandler struct {
	planStore   *store.PlanStore
	mealStore   *store.MealStore
	extrasStore *store.ShoppingExtrasStore
	og          *ourgroceries.Client // nil unless OurGroceries is configured
	cfg         config.Config
}

// NewShoppingHandler creates a ShoppingHandler. og may be nil.
func NewShoppingHandler(ps *store.PlanStore, ms *store.MealStore, es *store.ShoppingExtrasStore, og *ourgroceries.Client, cfg config.Config) *ShoppingHandler {
	return &ShoppingHandler{planStore: ps, mealStore: ms, extrasStore: es, og: og, cfg: cfg}
}

// ourGroceriesEnabled reports whether the live OurGroceries mirror is available.
func (h *ShoppingHandler) ourGroceriesEnabled() bool {
	return h.og != nil && h.cfg.OurGroceriesConfigured()
}

// HandleList renders the shopping list. The default "Planned" view is derived
// from the week's meal plan; "?view=list" mirrors the live shared OurGroceries
// list (the single source of truth both shoppers edit), when configured.
// GET /shopping?week=2025-W15&view=planned|list
func (h *ShoppingHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "list" && h.ourGroceriesEnabled() {
		h.renderLiveList(w, r)
		return
	}

	weekStart, err := parseWeekParam(r.URL.Query().Get("week"))
	if err != nil {
		weekStart = currentWeekStart()
	}

	// Monday to Sunday, both included.
	list, err := shopping.ForRange(r.Context(), h.planStore, h.mealStore, weekStart, weekStart.AddDate(0, 0, 6))
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to build shopping list", "err", err)
		return
	}

	extras, err := h.extrasStore.ListForWeek(r.Context(), isoWeekString(weekStart))
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to load extras", "err", err)
		return
	}

	data := tmplplan.ShoppingListData{
		WeekStart:           weekStart,
		List:                list,
		Extras:              extras,
		BasePath:            h.cfg.BasePath,
		OurGroceriesEnabled: h.ourGroceriesEnabled(),
	}

	page := tmplplan.ShoppingList(data)
	if r.Header.Get("HX-Request") == "true" {
		if err := page.Render(r.Context(), w); err != nil {
			slog.Error("render shopping list htmx", "err", err)
		}
		return
	}
	if err := layout.Base("Shopping List", h.cfg.BasePath, auth.UserFromContext(r.Context()), h.cfg.ShoppingList, page).Render(r.Context(), w); err != nil {
		slog.Error("render shopping list", "err", err)
	}
}

// HandleAddExtra adds an ad-hoc shopping item and returns the updated extras list.
// POST /shopping/extras  (body: week, text)
func (h *ShoppingHandler) HandleAddExtra(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		respondError(w, r, http.StatusBadRequest, "bad request")
		return
	}
	week := r.FormValue("week")
	text := r.FormValue("text")
	if week == "" || text == "" {
		respondError(w, r, http.StatusBadRequest, "week and text are required")
		return
	}

	if _, err := h.extrasStore.Add(r.Context(), week, text); err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to add item", "err", err)
		return
	}

	h.renderExtrasList(w, r, week)
}

// HandleToggleExtra flips the checked state of an extra item.
// POST /shopping/extras/{id}/toggle  (body: week, checked)
func (h *ShoppingHandler) HandleToggleExtra(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := r.ParseForm(); err != nil {
		respondError(w, r, http.StatusBadRequest, "bad request")
		return
	}
	week := r.FormValue("week")
	checked := r.FormValue("checked") == "true"

	if err := h.extrasStore.SetChecked(r.Context(), id, checked); err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to update item", "err", err)
		return
	}

	h.renderExtrasList(w, r, week)
}

// HandleRemoveExtra deletes an ad-hoc shopping item.
// DELETE /shopping/extras/{id}?week=...
func (h *ShoppingHandler) HandleRemoveExtra(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	week := r.URL.Query().Get("week")

	if err := h.extrasStore.Remove(r.Context(), id); err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to remove item", "err", err)
		return
	}

	h.renderExtrasList(w, r, week)
}

func (h *ShoppingHandler) renderExtrasList(w http.ResponseWriter, r *http.Request, week string) {
	extras, err := h.extrasStore.ListForWeek(r.Context(), week)
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to load extras", "err", err)
		return
	}
	if err := tmplplan.ExtrasList(week, extras, h.cfg.BasePath).Render(r.Context(), w); err != nil {
		slog.Error("render extras list", "err", err)
	}
}

// isoWeekString formats a time as its ISO week label, e.g. "2025-W15".
func isoWeekString(t time.Time) string {
	year, week := t.ISOWeek()
	return fmt.Sprintf("%d-W%02d", year, week)
}

// renderLiveList fetches and renders the live OurGroceries list mirror.
func (h *ShoppingHandler) renderLiveList(w http.ResponseWriter, r *http.Request) {
	items, err := h.og.GetList(r.Context(), h.cfg.OurGroceriesListID)
	if err != nil {
		respondError(w, r, http.StatusBadGateway, "failed to load OurGroceries list", "err", err)
		return
	}

	data := tmplplan.LiveListData{
		Items:    items,
		BasePath: h.cfg.BasePath,
	}

	page := tmplplan.LiveShoppingList(data)
	if r.Header.Get("HX-Request") == "true" {
		if err := page.Render(r.Context(), w); err != nil {
			slog.Error("render live shopping list htmx", "err", err)
		}
		return
	}
	if err := layout.Base("Shopping List", h.cfg.BasePath, auth.UserFromContext(r.Context()), h.cfg.ShoppingList, page).Render(r.Context(), w); err != nil {
		slog.Error("render live shopping list", "err", err)
	}
}
