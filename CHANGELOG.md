# Béilí Changelog

## v1.20.x (current)

- Added: share a recipe from another app and it is saved for you. On Android, Béilí appears in the share menu once installed; on iPhone, a shortcut you make once does the same (More → Save recipes from other apps)
- Added: a tab bar on phones for Plan, Meals, Add, Shopping and More, instead of the menu button
- Added: search results update as you type
- Added: a Paste button for recipe links, and the Share menu for sending a recipe to someone
- Changed: a new look throughout, in light and dark, with larger touch targets and easier to read text
- Changed: the plan on phones shows a week strip and seven days, with planned meals as photo cards
- Changed: recipes open with the photo, the times and "Start cooking"; editing, sharing and deleting are in the ⋯ menu
- Changed: dialogs open as sheets from the bottom of the screen on phones
- Fixed: on phones, adding or removing a planned meal did not show until the page was reloaded
- Fixed: recipes imported from some sites, including BBC Good Food, lacked their photo and servings
- Fixed: new ingredient and step fields were unreadable in light mode
- Fixed: iPhone zoomed in whenever a field was tapped

## v1.19.x

### v1.19.0
- Added: Cook Mode. "Start cooking" on a recipe shows one full-screen step at a time; swipe, or use Back and Next
- Added: in Cook Mode, tap an ingredient in a step to see how much you need, how it is prepared and which steps use it. Each step also lists its own ingredients, and the full list can be ticked off
- Added: tap a time such as "10 minutes" to start a timer. Several can run at once, and they carry on if you leave Cook Mode
- Added: Cook Mode keeps the chosen servings, and reopens at the step you were on for six hours
- Added: a "Keep screen on" button that shows whether the screen is really being kept on
- Fixed: the screen could still lock on iPhone while a recipe was open
- Fixed: the A− and A+ buttons did nothing when a recipe was opened from inside the app. They now change text only, and can go smaller than the normal size

## v1.18.x

### v1.18.0
- Added: Claude can read the meal plan over MCP with `get_meal_plan`
- Added: Claude can see how often and how recently each recipe was had with `get_meal_history`, to suggest meals you have not had lately
- Added: Claude can see what the plan needs and what is already on the shared OurGroceries list with `preview_shopping_list`
- Added: Claude can suggest the shopping for a range of dates with `propose_shopping_items`, leaving out ingredients you already have
- Added: an approval page under Pending for suggested shopping; nothing goes to OurGroceries until you tick the items and approve
- Changed: the Shopping page now adds ingredients up across recipes
- Changed: "Add to shopping list" writes amounts in one consistent form, such as "Olive oil (15ml)"
- Fixed: items are no longer added to OurGroceries twice after an unclear failure, and requests to it now time out

## v1.17.x

### v1.17.1
- Added: Claude can sign in to `/mcp` with OAuth (for example through Authelia) as well as with `MCP_TOKEN`; see the README for the new `MCP_OAUTH_*` settings

### v1.17.0
- Added: an MCP server at `/mcp` so Claude can search and read recipes and suggest edits or new ones (enabled by setting `MCP_TOKEN`; see the README)
- Added: a Pending queue for those suggestions; nothing changes until you approve it
- Added: review a suggested edit as a diff, then update the recipe or save it as a new version
- Added: review a suggested import in the normal recipe form before saving it
- Fixed: searches containing punctuation no longer fail

## v1.15.x

### v1.15.0
- Added: Béilí can be installed as an app on iOS and Android (Add to Home Screen / Install app), opening full-screen with its own icon

## v1.14.x

### v1.14.1
- Added: recipe cards now show a "Version N" badge when a recipe has been revised, so an original and its AI-revised fork with the same name can be told apart

## v1.11.x

### v1.11.7
- Changed: the release process now builds and publishes the image itself (full version, major tag and `latest`) before pushing to GitHub, and refuses to run with uncommitted changes

### v1.11.6
- Changed: stable releases now publish the full version tag, the major tag (e.g. `v1`) and `latest` to the homelab registry

### v1.11.5
- Changed: documentation wording only; no app changes

### v1.11.4
- Added: a `reimport` command (`go run ./cmd/reimport -data ./data`, dry run by default, `-apply` to write) that re-imports existing recipes through the scraper and AI clean-up in place, keeping ratings, cooked log and plan entries

### v1.11.3
- Fixed: searching by ingredient/tag chips now updates the address bar, so a search survives a page reload and can be bookmarked or shared
- Fixed: the search box icon rendered as a malformed glyph

### v1.11.2
- Fixed: imported ingredient notes no longer carry their own amounts or alternatives (e.g. "(use 1/2 teaspoon if salted)"), which would not scale with the recipe

### v1.11.1
- Added: Claude (Haiku) can now do the import clean-up instead of Gemini — set `AI_PROVIDER=anthropic` and `ANTHROPIC_API_KEY` (optional `ANTHROPIC_MODEL`, default `claude-haiku-5-5`)

### v1.11.0
- Changed: AI now cleans up a recipe once, when you import it from a URL — ingredients are rewritten into a standard form (metric, one plain number, e.g. "500 g carrots, sliced", "2 cloves garlic") and imperial amounts in the steps are converted to metric. Review the result in the form before saving.
- Changed: saving a recipe (new or edited) never calls AI, and never changes your serving count or quantities
- Changed: because imported lines are standardised, the +/− servings control and the plan's shopping list scale them exactly
- Changed: "Add to shopping list" now adds just the item and amount — "Carrots (500g)", "Garlic (2 cloves)", "Onions (3)" — with prep notes dropped, derived directly from the ingredient line

## v1.10.x

### v1.10.4
- Fixed: "Add to shopping list" no longer carries prep notes into the item name (e.g. "240 ml cherry tomatoes, halved" now pushes as "Cherry tomatoes (240ml)" instead of "Cherry tomatoes, halved (240ml)") — item names are now cleaned up by AI once when a recipe is saved, rather than parsed with a regex on every push. Existing recipes pick up clean names the next time they're saved (open → Save); until then they keep the old behaviour.

### v1.10.3
- Added: ad-hoc shopping list items ("Other items") for things not tied to a planned meal — add, check off, and remove, persisted per week
- Added: leftovers — plan a meal for extra days as leftovers of the same cooked batch; they show a "leftovers" badge on the calendar and don't add duplicate ingredients to the shopping list
- Added: a servings picker when assigning or adding a meal to the plan; the shopping list scales that meal's ingredients to the requested serving count (deterministic scaling, not AI) and shows "(N servings)" when it differs from the recipe's default
- Added: the shopping list header shows a live "n of N checked" progress count
- Added: recipe import now maps the source site's category (e.g. "Dinner, Lunch") to meal type chips, so more of the form is pre-filled
- Added: Baking and Drinks are now reachable from the Meals page filter, alongside Meals and Toddler
- Added: cross-site request protection — mutating requests (add/edit/delete) are rejected if they don't look like they came from this app
- Fixed: adding ingredient/tag search chips on the Meals page actually filters results now — previously the chips did nothing
- Fixed: filter chips (Show/Type/Stars) could show more than one as "selected" at once after clicking; exactly one per row is now highlighted
- Fixed: import success banner and meal cards showed broken pluralization ("9 ingredient s", "1 ingredients"); now reads correctly
- Fixed: removing a planned meal is touch-friendly (the remove button no longer requires hovering) and shows a 5-second "Removed — Undo" toast to restore it
- Fixed: the servings +/− buttons on a recipe page no longer shift position when the "(from N)" label appears
- Improved: Delete on a recipe page is now styled as a clear destructive action instead of looking disabled
- Improved: 404s (bad recipe links, unknown pages) now show a styled page with a link back to Meals, instead of a bare error
- Improved: recipe cards without an image show a placeholder instead of a broken gap in the grid; recipes with no ingredients show a nudge to add some
- Improved: editing a recipe now warns before discarding unsaved changes (Cancel button or closing the tab)
- Improved: Tailwind and htmx are now vendored and served locally instead of loaded from a CDN — the app works fully offline and isn't affected by CDN outages

### v1.10.2
- Changed: items sent to OurGroceries now carry the amount in the item name, e.g. "Butter (35g)", instead of in a separate note — amounts are visible at a glance in the OurGroceries apps

### v1.10.1
- Added: OurGroceries can now be configured directly in the Home Assistant add-on settings (email, password, and list ID)
- Changed: the Shopping List page is now shown by default — no extra configuration needed to see it

### v1.10.0
- Added: the Shopping List page now has a Planned / List toggle (when OurGroceries is configured). "List" shows your live shared OurGroceries list — including items added by others and items already checked off — so the meal planner and your real shopping list live behind one URL
- Improved: the live list shows each item's amount alongside it and marks off items that have already been bought; check items off in the OurGroceries app as usual

## v1.9.x

### v1.9.2
- Added: shopping items can now be sent straight to a shared OurGroceries list instead of via Home Assistant — each item carries its amount as a note (e.g. item "Mushrooms" with note "625g"), preserving metadata the HA shopping list couldn't. Configure with OURGROCERIES_EMAIL, OURGROCERIES_PASSWORD, and OURGROCERIES_LIST_ID; the existing webhook is used as a fallback when these aren't set

### v1.9.1
- Improved: ingredients added to the shopping list now lead with the item name and show the amount in brackets, e.g. "Mushrooms (625g)" instead of "625g mushrooms"; items without a measurable amount (e.g. "salt to taste") are sent unchanged

### v1.9.0
- Fixed: serving-size scaling on the recipe page is now accurate — fractions (1/2, 1 1/2, ¾), full-word units (tablespoons, teaspoons), bare counts ("5 large eggs") and ranges ("2 or 3 onions") all scale correctly; previously doubling "1/2 cup" could show "1/4 cup"
- Improved: scaling now runs server-side with kitchen-sensible rounding (940 g → 1.9 kg, kitchen fractions for cups/spoons, package sizes as "2 x 110 g pack") and never rescales temperatures, times, or dish dimensions
- Improved: AI recipe import is more reliable — structured responses, automatic retry on timeout, and recipes already at the target serving count are still converted to metric
- Fixed: a failed AI normalisation can no longer save a recipe with an incorrect serving count

## v1.8.x

### v1.8.7
- Fixed: Navigating to /meals via the sidebar now correctly shows the page header, search, Surprise Me, and Add Meal buttons without needing a full page refresh
- Removed: Redundant search input from the sidebar (search is available on the /meals page)

### v1.8.6
- Fixed: Meal list now loads all meals correctly — replaced the infinite-scroll spinner (which could get stuck) with a "Load more meals" button
- Fixed: Ingredient/tag search (chip builder) and filter chips now stay in sync — searches correctly preserve the active category, meal type, and star rating filters

### v1.8.5
- Added: `/api/plan/week` endpoint is now publicly accessible in Home Assistant mode, allowing HA dashboard cards and REST sensors to fetch the weekly meal plan without authentication

### v1.8.4
- Fixed: Instagram-imported recipes no longer fail to load due to Firefox's frame-ancestors blocking — the embedded player is replaced with a "Watch on Instagram" thumbnail card that opens the post in a new tab

### v1.8.3
- Fixed: Home Assistant addon build — pinned `templ` CLI to match `go.mod` and disabled Go VCS stamping so shallow clones build cleanly

### v1.8.2
- Added: Baking and Drinks meal categories alongside Main and Toddler

### v1.8.1
- Fixed: "Add Meal" button now works reliably in the Home Assistant mobile app and on mobile browsers — previously a tap could return 401 Unauthorized in the HA app or appear unresponsive on mobile
- Improved: AI recipe scaling now outputs metric units only (g, ml, kg, l), converts imperial measurements before scaling, and rounds to sensible whole numbers instead of fractions

### v1.8.0
- Added: Instagram post and reel imports — pasting an Instagram URL is auto-detected and the meal detail page now shows an embedded player in place of the hero image
- Added: Instagram is selectable as a source type when adding sources manually

## v1.7.x

### v1.7.0
- Changed: Meal Plan is now the landing page (was Meals)
- Added: mobile meal-plan view — rolling 4-day list anchored at today, with prev/next stepping ±4 days, Google Calendar 4-day-style. Desktop keeps the 7-day Mon–Sun grid
- Added: meal categories (Main / Toddler) — toddler recipes are kept out of the default meals list, plan calendar, and random picker unless explicitly requested via the new "Show: Toddler" filter
- Improved: serving-size scaling on the recipe page now scales numbers in instructions as well as ingredients, and is unit-aware (kg/g/mg/l/ml/tbsp/tsp/cups/oz/lb) so non-quantity numbers like step counts aren't accidentally rescaled

## v1.6.x

### v1.6.3
- Fixed: copy link button in Home Assistant now generates a URL via the HA panel path (`/hassio/ingress/beili/...`) instead of the raw ingress URL, so deep links work correctly on devices that haven't previously opened the addon through the sidebar

### v1.6.2
- Added: YouTube video title is now auto-filled when importing a YouTube URL

### v1.6.1
- Fixed: YouTube recipe cards now show the video thumbnail in the recipe list and search results

### v1.6.0
- Added: YouTube video embed on recipe detail page — recipes with a YouTube source now show an embedded player in place of the hero image
- Added: importing a YouTube URL auto-detects the video and pre-fills the source as type YouTube, prompting you to add the name and ingredients manually

## v1.5.x

### v1.5.0
- Added: copy link button on recipe detail page — copies the full recipe URL to the clipboard, useful in Home Assistant where the address bar shows the HA parent URL rather than the specific recipe
- Added: serving count is now persisted per recipe via localStorage, so your last-used serving size is remembered between visits

## v1.4.x

### v1.4.3
- Fixed: font size buttons on recipe detail now work correctly on web and mobile
- Added: leftovers support when assigning meals to the meal plan

### v1.4.2
- Fixed: Save recipe button no longer hangs indefinitely — loading state is now applied via `onsubmit` instead of `onclick`, preventing the browser from cancelling form submission
- Added a 30-second timeout on AI ingredient normalisation so a slow or unresponsive Gemini API doesn't block saves

### v1.4.1
-

## v1.3.x

### v1.3.4
- Fixed a JavaScript error that could occur when saving a recipe after Gemini normalisation

### v1.3.3
- Fixed: replaced deprecated `armv7` architecture with `armhf` for correct HA addon targeting

### v1.3.2
- Duplicate import prevention — importing a recipe from a URL you've already imported is now blocked

### v1.3.1
- Per-user recipe ratings with averaged display across all users

### v1.3.0
- Font size controls on recipe detail view (useful for cooking at a glance)
- Chip-based ingredient and tag search with AND/OR logic
- Servings scaler on recipe detail view
- Loading state on the Gemini save button

---

## v1.2.x

### v1.2.9
- Gemini model is now configurable via addon option and environment variable

### v1.2.8
- Updated default Gemini model to `gemini-2.5-flash`

### v1.2.7
- AI-powered recipe normalisation on save via Gemini — ingredients are scaled and standardised automatically

### v1.2.6
- Fixed ISO week start calculation for weeks beginning on Sunday

### v1.2.5 / v1.2.4 / v1.2.3 / v1.2.2 / v1.2.1
- Shopping list webhook to send ingredients directly to Home Assistant automations
- Webhook is configurable with just a webhook ID in the addon options
- Fixed webhook payload key collision with Jinja2's built-in `dict` method
- Fixed default webhook base URL to use `homeassistant:8123` in addon mode

### v1.2.0
- Light/dark mode following your device's colour scheme preference

---

## v1.1.x

### v1.1.3
- Fixed mobile search trigger and horizontal overflow issues

### v1.1.2 / v1.1.1 / v1.1.0
- Mobile-friendly navigation with top bar and hamburger drawer

---

## v1.0.x

Initial Home Assistant addon releases — core recipe management, URL scraping, meal plan calendar, shopping list, full-text search, and HA ingress support.
