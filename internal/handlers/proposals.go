package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/auth"
	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/layout"
	"github.com/craicoverflow/beili/internal/templates/meals"
	"github.com/craicoverflow/beili/internal/templates/proposals"
)

// ProposalsHandler serves the pages where a person reviews proposed changes.
type ProposalsHandler struct {
	proposalStore *store.ProposalStore
	mealStore     *store.MealStore
	planStore     *store.PlanStore
	ogClient      *ourgroceries.Client // nil when not configured
	cfg           config.Config

	// mu lets one shopping approval run at a time: Béilí is a single process.
	mu sync.Mutex
	// sends counts, by proposal ID, the times its items have been sent. Only a
	// page rendered with the current count may send, so neither a second tap nor
	// an old tab repeats an add that could not be confirmed. Guarded by mu.
	sends map[string]int
}

// NewProposalsHandler creates a ProposalsHandler. ogClient may be nil.
func NewProposalsHandler(proposalStore *store.ProposalStore, mealStore *store.MealStore, planStore *store.PlanStore,
	ogClient *ourgroceries.Client, cfg config.Config,
) *ProposalsHandler {
	return &ProposalsHandler{
		proposalStore: proposalStore, mealStore: mealStore, planStore: planStore, ogClient: ogClient, cfg: cfg,
		sends: map[string]int{},
	}
}

// HandleList shows the pending proposals, newest first.
// GET /proposals
func (h *ProposalsHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	pending, err := h.proposalStore.List(r.Context())
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to load proposals", "err", err)
		return
	}
	items := make([]proposals.Item, 0, len(pending))
	for _, p := range pending {
		name, err := h.recipeName(r.Context(), p)
		if err != nil {
			respondError(w, r, http.StatusInternalServerError, "failed to load proposals", "id", p.ID, "err", err)
			return
		}
		items = append(items, proposals.Item{Proposal: p, Name: name})
	}

	page := proposals.List(items, h.cfg.BasePath)
	if r.Header.Get("HX-Request") != "true" {
		page = layout.Base("Pending", h.cfg.BasePath, auth.UserFromContext(r.Context()), h.cfg.ShoppingList, page)
	}
	if err := page.Render(r.Context(), w); err != nil {
		slog.Error("render proposals list", "err", err)
	}
}

// recipeName names the recipe a proposal is about, or the date range of a
// shopping proposal. A deleted recipe or an unreadable payload gets a
// placeholder, so the proposal can still be discarded.
func (h *ProposalsHandler) recipeName(ctx context.Context, p models.Proposal) (string, error) {
	if p.Kind == models.ProposalKindImport {
		payload, err := p.ImportPayload()
		if err != nil {
			slog.Error("read import proposal", "id", p.ID, "err", err)
			return "Unreadable recipe", nil
		}
		return payload.Name, nil
	}
	if p.Kind == models.ProposalKindShopping {
		return shoppingName(p), nil
	}
	const deleted = "Deleted recipe"
	if p.MealID == nil {
		return deleted, nil
	}
	meal, err := h.mealStore.GetByID(ctx, *p.MealID, "")
	if errors.Is(err, sql.ErrNoRows) {
		return deleted, nil
	}
	if err != nil {
		return "", err
	}
	return meal.Name, nil
}

// shoppingName names a shopping proposal by its date range, such as
// "29 Dec – 4 Jan".
func shoppingName(p models.Proposal) string {
	name, err := dateRange(p)
	if err != nil {
		slog.Error("read shopping proposal", "id", p.ID, "err", err)
		return "Unreadable shopping list"
	}
	return name
}

// HandleCount renders the nav link to the pending list, or nothing when there
// is nothing pending.
// GET /proposals/count
func (h *ProposalsHandler) HandleCount(w http.ResponseWriter, r *http.Request) {
	count, err := h.proposalStore.Count(r.Context())
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to count proposals", "err", err)
		return
	}
	if count == 0 {
		return
	}
	if err := proposals.NavCount(count, h.cfg.BasePath).Render(r.Context(), w); err != nil {
		slog.Error("render proposals count", "err", err)
	}
}

// HandleDiscard deletes a proposal without touching any recipe.
// POST /proposals/{id}/discard
func (h *ProposalsHandler) HandleDiscard(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := h.discard(r.Context(), id); err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to discard proposal", "id", id, "err", err)
		return
	}
	http.Redirect(w, r, h.cfg.BasePath+"/proposals", http.StatusSeeOther)
}

// discard deletes a proposal. One already gone (after a double submit, say) is
// what the person asked for. It waits for a shopping approval in progress.
func (h *ProposalsHandler) discard(ctx context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.proposalStore.Delete(ctx, id); err != nil && !errors.Is(err, store.ErrProposalNotFound) {
		return err
	}
	delete(h.sends, id)
	return nil
}

// HandleReview shows what a proposal would change, for approval.
// GET /proposals/{id}
func (h *ProposalsHandler) HandleReview(w http.ResponseWriter, r *http.Request) {
	h.review(w, r, chi.URLParam(r, "id"), false)
}

// review renders the review page against the recipe as it is now.
// staleOnSubmit re-renders it after an approval hit a changed recipe.
func (h *ProposalsHandler) review(w http.ResponseWriter, r *http.Request, id string, staleOnSubmit bool) {
	p, err := h.proposalStore.GetByID(r.Context(), id)
	if errors.Is(err, store.ErrProposalNotFound) {
		respondNotFound(w, r, h.cfg.BasePath)
		return
	}
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to load proposal", "id", id, "err", err)
		return
	}
	if p.Kind == models.ProposalKindImport {
		payload, err := p.ImportPayload()
		if err != nil {
			respondError(w, r, http.StatusInternalServerError, "failed to read proposal", "id", id, "err", err)
			return
		}
		meal, sources := importedMeal(*payload)
		h.renderImport(w, r, http.StatusOK, p.ID, &meal, sources, nil)
		return
	}
	if p.Kind == models.ProposalKindShopping {
		h.reviewShopping(w, r, *p)
		return
	}

	var meal *models.Meal
	if p.MealID != nil {
		meal, err = h.mealStore.GetByID(r.Context(), *p.MealID, "")
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			respondError(w, r, http.StatusInternalServerError, "failed to load recipe", "id", id, "err", err)
			return
		}
	}
	if meal == nil {
		h.renderReview(w, r, http.StatusOK, proposals.DeletedRecipe(p.ID, h.cfg.BasePath))
		return
	}

	payload, err := p.EditPayload()
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to read proposal", "id", id, "err", err)
		return
	}
	data := proposals.NewEditData(*p, *meal, *payload)
	status := http.StatusOK
	if staleOnSubmit {
		data.StaleOnSubmit, status = true, http.StatusConflict
	}
	h.renderReview(w, r, status, proposals.EditReview(data, h.cfg.BasePath))
}

func (h *ProposalsHandler) renderReview(w http.ResponseWriter, r *http.Request, status int, page templ.Component) {
	if r.Header.Get("HX-Request") != "true" {
		page = layout.Base("Review suggestion", h.cfg.BasePath, auth.UserFromContext(r.Context()), h.cfg.ShoppingList, page)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := page.Render(r.Context(), w); err != nil {
		slog.Error("render proposal review", "err", err)
	}
}

// HandleUpdate applies an edit proposal to its recipe.
// POST /proposals/{id}/update
func (h *ProposalsHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	h.approveEdit(w, r, h.proposalStore.ApproveEditUpdate)
}

// HandleFork saves an edit proposal as a new version of its recipe.
// POST /proposals/{id}/fork
func (h *ProposalsHandler) HandleFork(w http.ResponseWriter, r *http.Request) {
	h.approveEdit(w, r, h.proposalStore.ApproveEditFork)
}

func (h *ProposalsHandler) approveEdit(w http.ResponseWriter, r *http.Request,
	approve func(context.Context, string, time.Time) (*models.Meal, error),
) {
	id := chi.URLParam(r, "id")
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	// The recipe as the reviewer saw it, so a later change is never overwritten.
	seen, err := time.Parse(time.RFC3339Nano, r.FormValue("base_updated_at"))
	if err != nil {
		respondError(w, r, http.StatusBadRequest, "bad request")
		return
	}

	meal, err := approve(r.Context(), id, seen)
	switch {
	case errors.Is(err, store.ErrProposalNotFound):
		// Already approved or discarded: a double tap, say.
		http.Redirect(w, r, h.cfg.BasePath+"/proposals", http.StatusSeeOther)
	case errors.Is(err, store.ErrStaleProposal):
		h.review(w, r, id, true)
	case errors.Is(err, store.ErrMealNotFound):
		h.review(w, r, id, false)
	case err != nil:
		respondError(w, r, http.StatusInternalServerError, "failed to save recipe", "id", id, "err", err)
	default:
		http.Redirect(w, r, h.cfg.BasePath+"/meals/"+meal.ID, http.StatusSeeOther)
	}
}

func importedMeal(p models.ImportProposalPayload) (models.Meal, []models.Source) {
	return models.Meal{
		Name:         p.Name,
		Description:  p.Description,
		Category:     p.Category,
		MealTypes:    p.MealTypes,
		Cuisine:      p.Cuisine,
		PrepTime:     p.PrepTime,
		CookTime:     p.CookTime,
		Servings:     p.Servings,
		Ingredients:  p.Ingredients,
		Instructions: p.Instructions,
		ImageURL:     p.ImageURL,
		Notes:        p.Notes,
	}, p.Sources
}

func (h *ProposalsHandler) renderImport(w http.ResponseWriter, r *http.Request, status int,
	id string, meal *models.Meal, sources []models.Source, errs map[string]string,
) {
	base := h.cfg.BasePath + "/proposals/" + id
	h.renderReview(w, r, status,
		meals.ImportProposalForm(meal, sources, base+"/import", base+"/discard", h.cfg.BasePath, errs))
}

// HandleImport saves an import proposal as the owner left it in the form.
// POST /proposals/{id}/import
func (h *ProposalsHandler) HandleImport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		respondError(w, r, http.StatusBadRequest, "bad request")
		return
	}
	p, ok := h.pendingImport(w, r, id)
	if !ok {
		return
	}

	meal, sources, errs := parseMealForm(r)
	if len(errs) > 0 {
		h.renderImport(w, r, http.StatusUnprocessableEntity, p.ID, &meal, sources, errs)
		return
	}
	for _, src := range sources {
		if src.URL == "" {
			continue
		}
		existing, err := h.mealStore.GetBySourceURL(r.Context(), src.URL)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			respondError(w, r, http.StatusInternalServerError, "failed to check for duplicates", "id", id, "err", err)
			return
		}
		if existing != nil {
			// The match may be this proposal, just saved by a double tap.
			if _, ok := h.pendingImport(w, r, id); !ok {
				return
			}
			errs["duplicate_url"] = existing.ID
			h.renderImport(w, r, http.StatusUnprocessableEntity, p.ID, &meal, sources, errs)
			return
		}
	}

	err := h.proposalStore.ApproveImport(r.Context(), id, &meal, sources)
	switch {
	case errors.Is(err, store.ErrProposalNotFound):
		http.Redirect(w, r, h.cfg.BasePath+"/proposals", http.StatusSeeOther)
	case err != nil:
		respondError(w, r, http.StatusInternalServerError, "failed to save recipe", "id", id, "err", err)
	default:
		http.Redirect(w, r, h.cfg.BasePath+"/meals/"+meal.ID, http.StatusSeeOther)
	}
}

// pendingImport loads an import proposal, writing the response itself and
// returning false when there is none to act on. One that has gone was already
// approved or discarded, so that goes back to the list.
func (h *ProposalsHandler) pendingImport(w http.ResponseWriter, r *http.Request, id string) (*models.Proposal, bool) {
	p, err := h.proposalStore.GetByID(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrProposalNotFound):
		http.Redirect(w, r, h.cfg.BasePath+"/proposals", http.StatusSeeOther)
	case err != nil:
		respondError(w, r, http.StatusInternalServerError, "failed to load proposal", "id", id, "err", err)
	case p.Kind != models.ProposalKindImport:
		respondNotFound(w, r, h.cfg.BasePath)
	default:
		return p, true
	}
	return nil, false
}
