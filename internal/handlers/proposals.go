package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"

	"github.com/craicoverflow/beili/internal/auth"
	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/layout"
	"github.com/craicoverflow/beili/internal/templates/proposals"
)

// ProposalsHandler serves the pages where a person reviews proposed changes.
type ProposalsHandler struct {
	proposalStore *store.ProposalStore
	mealStore     *store.MealStore
	cfg           config.Config
}

// NewProposalsHandler creates a ProposalsHandler.
func NewProposalsHandler(proposalStore *store.ProposalStore, mealStore *store.MealStore, cfg config.Config) *ProposalsHandler {
	return &ProposalsHandler{proposalStore: proposalStore, mealStore: mealStore, cfg: cfg}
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

// recipeName names the recipe a proposal is about. A deleted recipe or an
// unreadable payload gets a placeholder, so the proposal can still be discarded.
func (h *ProposalsHandler) recipeName(ctx context.Context, p models.Proposal) (string, error) {
	if p.Kind == models.ProposalKindImport {
		payload, err := p.ImportPayload()
		if err != nil {
			slog.Error("read import proposal", "id", p.ID, "err", err)
			return "Unreadable recipe", nil
		}
		return payload.Name, nil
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
	// Already gone (a double submit, say) is what the person asked for.
	if err := h.proposalStore.Delete(r.Context(), id); err != nil && !errors.Is(err, store.ErrProposalNotFound) {
		respondError(w, r, http.StatusInternalServerError, "failed to discard proposal", "id", id, "err", err)
		return
	}
	http.Redirect(w, r, h.cfg.BasePath+"/proposals", http.StatusSeeOther)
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
	if p.Kind != models.ProposalKindEdit {
		respondError(w, r, http.StatusNotImplemented, "reviewing imports isn't available yet")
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
