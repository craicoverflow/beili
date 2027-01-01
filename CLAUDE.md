# CLAUDE.md

App runs at http://localhost:8080 by default.

## Critical constraints

**Templates**: Always edit `.templ` sources — never hand-edit `*_templ.go`. Run `make generate` after editing templates if not using `make dev`.

**Migrations**: Add new migrations as `NNN_description.sql` in `internal/db/migrations/` — never modify existing migration files. They are embedded at compile time and run in filename order.

**Store layer**: No interface abstraction — handlers depend on store structs directly. `MealTypes` and `StringList` on `models.Meal` are JSON TEXT in SQLite with custom `driver.Valuer`/`sql.Scanner` — don't swap these for native slice types.

**No CGO**: Uses `modernc.org/sqlite` (pure Go). Do not introduce CGO dependencies.

**Releases**: Run `scripts/release.sh x.y.z` from a clean, up-to-date `main` (no `make` needed; works on the homelab server and macOS). It bumps `addon/config.yaml`, creates the matching tag, pushes the image, then pushes to GitHub. The add-on Dockerfile clones by tag — a missing tag breaks HA builds.

**Serving scaling**: two layers, keep them separate. Gemini normalises recipes once at import/save (to `BASE_SERVINGS`, metric units). The +/− control on the meal detail page calls `GET /meals/{id}/scale`, which uses the deterministic scaler in `internal/scaling` (heavily tested) and re-renders via HTMX OOB swaps — never reintroduce client-side JS quantity parsing.

## Non-obvious gotchas

- `SUPERVISOR_TOKEN` env var switches the app into Home Assistant mode (port 8099, JSON logging, `INGRESS_PATH` prefix). Don't remove this env check.
- HTMX drives most interactions — full-page nav uses explicit `hx-boost` is intentionally avoided on some routes (reverted due to plan calendar button breakage).
- FTS5 full-text search is baked into the SQLite schema — use it for search queries rather than `LIKE`.
- Recipe feedback/fork: a fork is a meal with `parent_meal_id`; "superseded" is derived from fork existence (never stored), and `ListFilters.HideSuperseded` drops superseded parents from the random picker and plan assign modal. AI revision (`ai.Reviser`, Sonnet via `ANTHROPIC_REVISE_MODEL`) needs `ANTHROPIC_API_KEY`; the diff shown for review is computed in `internal/revision`, never taken from the model.
- Page behaviour (text size, wake lock, Cook Mode, timers) lives in `static/app.js` with listeners delegated from `document`. Don't attach listeners from an inline `<script>` in a page: htmx inserts nodes one at a time, so the script runs before the elements after it exist. Safari only grants a wake lock during a tap, so it is requested on taps, not just on load.
- Link `static/` CSS and JS with `static.URL(...)`, which adds a content hash: the production proxy caches assets. Run `make css` after using new Tailwind classes, including in `static/app.js`.
- Cook Mode (`GET /meals/{id}/cook`) finds ingredients and times in step text with the deterministic matcher in `internal/cooking`, after scaling. Add a case to its table tests when fixing a wrong match.
- UI building blocks are in `tailwind/input.css` (`.btn`, `.card`, `.field`, `.chip`, `.sheet`, `.tick`) and `internal/templates/components/ui.templ` (`Icon`, `Photo`, and `Go(url)` for in-app links). Use them instead of repeating utility classes. Colours are CSS variables with a light and a dark value; don't use fixed shades such as `zinc-700`.
- The plan page holds a phone and a desktop copy of every slot, with ids `m-cell-…` and `cell-…`. Requests carry `view`, and responses go through `CellsResponse` so both copies update.
- `GET /share` only imports by itself when `Sec-Fetch-Site` is not cross-site. Keep that check: otherwise any website could add recipes. Its link must come first in the query string, because the login redirect drops everything after an `&`.
