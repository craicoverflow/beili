package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"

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
