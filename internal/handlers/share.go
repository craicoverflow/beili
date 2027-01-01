package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"

	"github.com/craicoverflow/beili/internal/auth"
	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/models"
	"github.com/craicoverflow/beili/internal/scraper"
	"github.com/craicoverflow/beili/internal/store"
	"github.com/craicoverflow/beili/internal/templates/layout"
	"github.com/craicoverflow/beili/internal/templates/meals"
)

// shareTimeout bounds one import: fetching the page, then up to two AI calls.
const shareTimeout = 90 * time.Second

// ShareHandler saves recipes from links shared by other apps: Android's share
// menu (share_target in static/manifest.webmanifest) and an iOS shortcut.
type ShareHandler struct {
	scrape *ScrapeHandler
	store  *store.MealStore
	cfg    config.Config
	// saving stops two imports of one link both finding it is not saved yet.
	saving sync.Mutex
}

// NewShareHandler creates a ShareHandler that reads recipes with scrape.
func NewShareHandler(scrape *ScrapeHandler, s *store.MealStore, cfg config.Config) *ShareHandler {
	return &ShareHandler{scrape: scrape, store: s, cfg: cfg}
}

// HandleShare receives a shared link and shows a page that imports it.
// GET /share?text=…&url=…
//
// The import itself is a POST made by that page, so that it has the usual CSRF
// check. It starts by itself unless another site opened the page: sharing sends
// "Sec-Fetch-Site: none", because no page is involved.
func (h *ShareHandler) HandleShare(w http.ResponseWriter, r *http.Request) {
	link := sharedLink(r.URL)
	if link == "" {
		h.render(w, r, "Nothing to save", meals.ShareFailed("", "There's no link here",
			"Béilí saves recipes from web links, and there wasn't one in what was shared.", h.cfg.BasePath))
		return
	}
	// Videos have no recipe to read, so they need the form.
	if models.IsYouTubeURL(link) || models.IsInstagramURL(link) {
		http.Redirect(w, r, h.cfg.BasePath+"/meals/new?import_url="+url.QueryEscape(link), http.StatusSeeOther)
		return
	}
	site := r.Header.Get("Sec-Fetch-Site")
	auto := site == "none" || site == "same-origin" || site == "same-site"
	h.render(w, r, "Saving recipe", meals.SharePage(link, auto, h.cfg.BasePath))
}

// HandleImport reads the recipe at a link and saves it.
// POST /share (body: url)
func (h *ShareHandler) HandleImport(w http.ResponseWriter, r *http.Request) {
	link := findLink(r.FormValue("url"))
	if link == "" {
		respondError(w, r, http.StatusBadRequest, "that is not a web link")
		return
	}

	// Carry on if the phone goes back to the other app before it is done.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), shareTimeout)
	defer cancel()

	id, existing, err := h.importLink(ctx, link)
	switch {
	case errors.Is(err, scraper.ErrNoRecipeFound):
		slog.Info("shared link has no recipe", "url", link)
		h.render(w, r, "Nothing to save", meals.ShareFailed(link, "No recipe found",
			"Béilí couldn't find a recipe it can read on this page.", h.cfg.BasePath))
		return
	case errors.Is(err, errFetch):
		slog.Warn("fetch shared link", "url", link, "err", err)
		h.render(w, r, "Couldn't open the page", meals.ShareFailed(link, "Couldn't open the page",
			"The site didn't respond, or doesn't let Béilí read it.", h.cfg.BasePath))
		return
	case err != nil:
		respondError(w, r, http.StatusInternalServerError, "failed to save the recipe", "url", link, "err", err)
		return
	}

	path := h.cfg.BasePath + "/meals/" + id
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	meal, err := h.store.GetByID(ctx, id, userIDFromRequest(r))
	if err != nil {
		respondError(w, r, http.StatusInternalServerError, "failed to load meal", "id", id, "err", err)
		return
	}
	// Replace, not push: Back must not return to the page that imports.
	w.Header().Set("HX-Replace-Url", path)
	h.render(w, r, meal.Name, meals.ImportedPage(meal, existing, h.cfg.BasePath, h.cfg.ShoppingPushEnabled(), h.cfg.IsHA))
}

// HandleSetup explains how to add Béilí to a phone's share menu.
// GET /share/setup
func (h *ShareHandler) HandleSetup(w http.ResponseWriter, r *http.Request) {
	android := strings.Contains(r.UserAgent(), "Android")
	h.render(w, r, "Save from other apps", meals.ShareSetup(android, h.cfg.BasePath))
}

var errFetch = errors.New("could not fetch the page")

// importLink saves the recipe at link and returns its ID, or the ID of the meal
// already saved from it.
func (h *ShareHandler) importLink(ctx context.Context, link string) (id string, existing bool, err error) {
	if id, err := h.savedFrom(ctx, link); id != "" || err != nil {
		return id, true, err
	}

	data, err := h.scrape.fetch(ctx, link)
	if errors.Is(err, scraper.ErrNoRecipeFound) {
		return "", false, err
	}
	if err != nil {
		return "", false, errors.Join(errFetch, err)
	}
	if data.Name == "" || len(data.Ingredients) == 0 {
		return "", false, scraper.ErrNoRecipeFound // not enough to be worth saving unseen
	}

	h.saving.Lock()
	defer h.saving.Unlock()
	if id, err := h.savedFrom(ctx, link); id != "" || err != nil {
		return id, true, err
	}
	meal := &models.Meal{
		Name:         data.Name,
		Description:  data.Description,
		Category:     models.CategoryMain,
		MealTypes:    data.MealTypes,
		Cuisine:      data.Cuisine,
		PrepTime:     data.PrepTime,
		CookTime:     data.CookTime,
		Servings:     data.Servings,
		Ingredients:  data.Ingredients,
		Instructions: data.Instructions,
		ImageURL:     data.ImageURL,
	}
	source := models.Source{Type: models.SourceTypeURL, URL: link, Title: data.Name}
	if err := h.store.Create(ctx, meal, []models.Source{source}); err != nil {
		return "", false, err
	}
	return meal.ID, false, nil
}

// savedFrom returns the ID of the meal saved from link, or "".
func (h *ShareHandler) savedFrom(ctx context.Context, link string) (string, error) {
	meal, err := h.store.GetBySourceURL(ctx, link)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return meal.ID, nil
}

func (h *ShareHandler) render(w http.ResponseWriter, r *http.Request, title string, page templ.Component) {
	if r.Header.Get("HX-Request") != "true" {
		page = layout.Base(title, h.cfg.BasePath, auth.UserFromContext(r.Context()), h.cfg.ShoppingList, page)
	}
	if err := page.Render(r.Context(), w); err != nil {
		slog.Error("render share page", "err", err)
	}
}

// sharedLink finds the link in a share request. Android puts it in text, often
// after the page's title. The iOS shortcut adds it to the end of "?url="
// without encoding it, so there everything after that belongs to the link.
func sharedLink(u *url.URL) string {
	if raw, ok := strings.CutPrefix(u.RawQuery, "url="); ok && linkRe.MatchString(raw) {
		return findLink(raw)
	}
	q := u.Query()
	for _, name := range []string{"url", "text"} {
		if link := findLink(q.Get(name)); link != "" {
			return link
		}
	}
	return ""
}

var linkRe = regexp.MustCompile(`(?i)https?://[^\s<>"]+`)

// findLink returns the first web link in text, without the parts that only
// track where it was shared, or "".
func findLink(text string) string {
	u, err := url.Parse(strings.TrimRight(linkRe.FindString(text), ".,;)"))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	u.Fragment = ""
	q := u.Query()
	tracked := false
	for name := range q {
		switch {
		case strings.HasPrefix(name, "utm_"), name == "fbclid", name == "gclid", name == "igsh":
			q.Del(name)
			tracked = true
		}
	}
	if tracked {
		u.RawQuery = q.Encode()
	}
	return u.String()
}
