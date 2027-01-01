# Béilí

A family meal database and weekly meal planner — runs as a Home Assistant addon or standalone locally.

## Features

- Store meals with ingredients, prep/cook time, cuisine, servings, ratings, and step-by-step instructions
- Multiple source types per meal: URL, book page, YouTube, or freeform notes
- Auto-fill form fields by pasting a recipe URL (schema.org/Recipe scraping)
- Import a full meal directly from a recipe URL in one click
- Save a recipe by sharing it from another app on Android or iPhone
- Recipe images scraped from og:image / twitter:card meta tags
- Full-text search across name, description, cuisine, and ingredients
- Filter by meal type and star rating
- Weekly meal plan calendar — assign meals to breakfast/lunch/dinner/snack slots
- Weekly shopping list — aggregated ingredients for the current plan
- Cook log — mark meals as cooked and track history
- Duplicate a meal to create variations
- Export/import meals as JSON
- Random meal picker
- JSON API for Home Assistant sensor integration

## Tech stack

- **Go** single binary with **SQLite** (no CGO, cross-compilation friendly)
- **Templ** type-safe templates + **HTMX** for SPA-like UX without a JS framework
- **Tailwind CSS** for styling

---

## Local development

### Prerequisites

- Go 1.25+
- [Templ](https://templ.guide/) — `go install github.com/a-h/templ/cmd/templ@latest`
- [Air](https://github.com/air-verse/air) (optional, for live reload) — `go install github.com/air-verse/air@latest`

### Run

```bash
# Build and run
make build
./bin/server

# Or with live reload
make dev
```

Open http://localhost:8080 — redirects to `/meals`.

### Environment variables

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | HTTP listen port |
| `DATA_DIR` | `./data` | Directory for the SQLite database |
| `SUPERVISOR_TOKEN` | _(unset)_ | Set by HA; enables HA mode (port 8099, JSON logs) |
| `INGRESS_PATH` | _(unset)_ | URL prefix injected by HA ingress proxy |
| `MCP_TOKEN` | _(unset)_ | Bearer token that enables `/mcp`. At least 32 characters; generate one with `openssl rand -hex 32`. Unset or shorter, and `/mcp` returns 404 |
| `PUBLIC_URL` | _(unset)_ | Public base URL (e.g. `https://beili.example.com`), used for the review links returned by `propose_edit`, `propose_import` and `propose_shopping_items`, and required for OAuth sign-in |
| `MCP_OAUTH_ISSUER` | _(unset)_ | Issuer URL of the OAuth server that signs users in to `/mcp` (e.g. `https://auth.example.com`) |
| `MCP_OAUTH_CLIENT_ID` | _(unset)_ | OAuth client registered there for Béilí |
| `MCP_OAUTH_CLIENT_SECRET` | _(unset)_ | That client's secret, in plain text. Sign-in is on only when all three `MCP_OAUTH_*` variables, `MCP_TOKEN` and `PUBLIC_URL` are set |
| `MCP_PUBLIC_URL` | _(unset)_ | Full public URL of the MCP endpoint (e.g. `https://beili-mcp.example.com/mcp`), if it differs from `PUBLIC_URL` + `/mcp`. It must match the connector URL and the OAuth client's `audience`. `PUBLIC_URL` is still required and still used for review links |
| `MCP_ALLOWED_SUBJECTS` | _(unset)_ | Comma-separated OIDC subject (`sub`) values allowed to sign in to `/mcp`. Others are refused and their `sub` is logged. Unset or empty allows any user the OAuth server signs in. Does not apply to `MCP_TOKEN` |

### Make targets

```bash
make build              # templ generate + go build
make dev                # live reload with Air
make test               # go test ./...
make lint               # run golangci-lint
make seed               # seed the database with sample data
make build-linux-amd64  # cross-compile for HA amd64
make build-linux-arm64  # cross-compile for HA arm64
make docker-build       # build the addon Docker image locally
make clean              # remove bin/ and generated *_templ.go files
```

---

## Sharing recipes from a phone

Share a recipe page from any app and Béilí saves it: name, photo, ingredients and
method. **More → Save recipes from other apps** has the steps for each phone.

- **Android:** install Béilí from Chrome and it appears in the share menu (the
  manifest's `share_target`). If it was installed before this was added, remove
  it and install it again.
- **iPhone:** Safari does not let web apps into the share menu, so you make a
  one-action shortcut that opens `https://<your Béilí address>/share?url=`
  followed by the Shortcut Input.

Both open `/share`, which imports straight away when the phone opened it, and
asks first when another website did. A link that was already imported opens the
recipe you have. Your normal login still applies.

## Import bookmarklet

Create a browser bookmark (any browser) with this as the URL. Click it on any
recipe page and Béilí opens in a new tab and auto-runs the import:

```text
javascript:window.open('https://beili.phelanenda.com/meals/new?import_url='+encodeURIComponent(location.href))
```

It only passes the page URL, so auth is your normal login session. Swap the
host if you run Béilí elsewhere.

## MCP server (Claude)

With `MCP_TOKEN` set, Claude can work with your recipes, read your meal plan and
suggest your shopping, through `/mcp`:

| Tool | What it does |
|---|---|
| `list_recipes` | Search and list recipes |
| `get_recipe` | Read one recipe in full |
| `get_meal_plan` | Read the meal plan for a range of dates |
| `get_meal_history` | See what has not been had lately |
| `preview_shopping_list` | See what the plan needs and what is already on the OurGroceries list |
| `propose_edit` | Suggest changes to a recipe |
| `propose_import` | Suggest a new recipe |
| `propose_shopping_items` | Suggest adding what the plan needs to the OurGroceries list |

`preview_shopping_list` and `propose_shopping_items` need the shopping list
feature: they are not offered when `FEATURE_SHOPPING_LIST=false`. Without
OurGroceries the preview lists what the plan needs but cannot say what you already
have, and nothing can be proposed.

Claude cannot save anything itself. Every suggestion waits under **Pending** in
Béilí until you approve or discard it. An edit can update the recipe or be saved
as a new version; an import opens in the recipe form so you can correct it first.

Nothing is sent to OurGroceries until you approve. The approval page works the
items out again from the plan and the list as they are then, and you tick what to
add; Claude can only leave ingredients out, not add items or choose amounts.
Béilí reads the list back after sending, and if it cannot confirm an item it keeps
the suggestion and tells you to check OurGroceries before trying again.

The Home Assistant addon does not pass `MCP_TOKEN` through, so this is for
standalone deployments.

### Nginx Proxy Manager

If a login such as Authelia protects Béilí, `/mcp` needs to skip it, because the
bearer token is its protection. Check this exact-match rule against your existing
proxy host config before adding it:

```nginx
location = /mcp {
    auth_request off;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;
    # Fixed path on purpose: do not include proxy.conf here, it forwards the raw request path.
    proxy_pass $forward_scheme://$server:$port/mcp;
}
```

Keep it as `location = /mcp`, so that no other path skips the login.

For OAuth sign-in, the discovery document must skip the login too:

```nginx
location = /.well-known/oauth-protected-resource {
    auth_request off;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_pass $forward_scheme://$server:$port/.well-known/oauth-protected-resource;
}
```

### OAuth sign-in (Authelia)

Béilí can also accept access tokens from an OAuth server, which it checks by
token introspection. `MCP_TOKEN` keeps working alongside. In Authelia (4.39),
register a client like this:

```yaml
- client_id: 'beili-mcp'
  client_name: 'Béilí MCP (Claude)'
  client_secret: '<hash from: authelia crypto hash generate pbkdf2>'
  public: false
  authorization_policy: 'two_factor'
  require_pkce: true
  pkce_challenge_method: 'S256'
  # Béilí only accepts tokens issued for this URL.
  audience: ['https://<your Béilí address>/mcp']
  requested_audience_mode: 'implicit'
  redirect_uris:
    - 'https://claude.ai/api/mcp/auth_callback'
    - 'https://claude.com/api/mcp/auth_callback'
  scopes: ['openid', 'profile', 'email', 'offline_access']
  response_types: ['code']
  grant_types: ['authorization_code', 'refresh_token']
  token_endpoint_auth_method: 'client_secret_post' # what Claude sends
  introspection_endpoint_auth_method: 'client_secret_basic' # what Béilí sends
```

Then set the `MCP_OAUTH_*` variables and restart Béilí. A revoked token can keep
working for up to a minute, because accepted tokens are cached that long.

### Connect Claude

Claude connects from Anthropic's servers, so `/mcp` and the OAuth server must
both be reachable from the public internet. An address that only works on your
LAN or VPN fails with "No response from this URL".

Add a custom connector with the URL `https://<your Béilí address>/mcp`, then
either:

- **OAuth:** enter the client ID (`beili-mcp`) and client secret in the
  connector's advanced OAuth settings, and sign in when asked.
- **Token:** add a request header named `authorization` with the value
  `Bearer <token>`.

To check the endpoint from a terminal (with `MCP_TOKEN` set in your shell):

```bash
curl https://<your Béilí address>/mcp \
  -H "Authorization: Bearer $MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

It should list the four tools.

## Home Assistant installation

1. In HA, go to **Settings → Add-ons → Add-on Store → ⋮ → Repositories**.
2. Add `https://github.com/craicoverflow/beili`.
3. Install **Béilí** from the store.
4. Start the addon — the panel icon appears in the HA sidebar.

The addon uses HA ingress, so no port forwarding is needed. Data is stored in `/data/meals.db` inside the addon container (backed by the HA `data` map).

### Home Assistant JSON API

When running in HA mode, a JSON API is available for use in sensors and automations:

- `GET /api/plan/today` — today's meals (breakfast/lunch/dinner/snack)
- `GET /api/plan/week` — the current week's meal plan

---

## Project structure

```
cmd/server/          Entry point
cmd/seed/            Database seeder
internal/
  config/            HA vs local mode detection
  auth/              X-Remote-User middleware (HA ingress auth)
  db/                SQLite open + migration runner
  db/migrations/     SQL migrations (meals, sources, meal_plan, cook_log, FTS5)
  models/            Meal, Source, MealPlanEntry, CookedLog structs
  store/             MealStore, PlanStore (CRUD + FTS search)
  scraper/           schema.org/Recipe URL scraper
  handlers/          HTTP handlers (meals, plan, search, scrape, shopping, export, api)
  templates/         Templ components (layout, meals, plan, components)
addon/               HA addon metadata and Dockerfile
```
