# libgen-books — AI Conventions

Primary reader is often an LLM agent. Prefer small greps, small modules, and headless tests.

## Rule #1: TDD is mandatory

Before writing production code:

1. Write the test (`*_test.go`)
2. Run focused: `go test ./... -v -run TestName`
3. Confirm it **fails** for the right reason
4. Write the **minimal** code to pass
5. Run `amarra-cais test`

## Clean code for agents

| Priority | Rule                                                                                                   |
| -------- | ------------------------------------------------------------------------------------------------------ |
| 1        | **Small units** — functions ~4–20 lines; files target 200–300 lines, hard cap ~500                     |
| 2        | **SRP** — one reason to change per file/package                                                        |
| 3        | **Greppable names** — unique domain nouns; avoid `data`, `handler`, `Manager`, `util` as primary names |
| 4        | **Comments = WHY** — security, SQLite, CSRF/cookie, Drive vs full HTML. No narrating WHAT              |
| 5        | **Inject deps** — handlers take `Store`, `*view.Renderer`, `cais.Config` via constructor               |
| 6        | **Early returns** — max ~2 nesting levels                                                              |
| 7        | **Errors with values** — `fmt.Errorf("...: %w", err)`                                                  |
| 8        | **Headless tests** — SQLite `:memory:`; no manual seed for unit tests                                  |

## Demo data

Seeds and fixtures come from `pkg/cais/fakedata` (`Name`, `Title`, `Email`, `Sentence`, `URL`, `Date`) — `fakedata.Seed(42)` pins a reproducible sequence for tests.

## Layout

| Path                        | Responsibility                            |
| --------------------------- | ----------------------------------------- |
| `cmd/server/`               | Entry point                               |
| `cmd/cli/`                  | search, download, import, dump            |
| `cmd/mcp/`                  | MCP stdio server                          |
| `internal/libgen/`          | mirror client (search, handshake, dumps)  |
| `internal/sources/`         | provider chain (libgen → annas over ipfs) |
| `internal/annas/`           | Anna's Archive md5 page → IPFS CID        |
| `internal/ipfs/`            | public gateway racing                     |
| `internal/catalog/`         | SQLite catalog + FTS5 + snapshot import   |
| `internal/cache/`           | persists live hits in the catalog         |
| `internal/config/`          | `LIBGEN_*` env                            |
| `internal/mcpserver/`       | MCP tools                                 |
| `internal/app/`             | Bootstrap, `registerRoutes`               |
| `internal/handlers/`        | HTTP handlers (`view.Write`)              |
| `internal/store/`           | SQLite + migrations                       |
| `internal/models/`          | Domain structs                            |
| `web/templates/layouts/`    | Amarra layout (`#amarra-main`)            |
| `web/templates/pages/`      | HTML pages                                |
| `web/templates/components/` | App component overrides                   |
| `web/static/`               | CSS, `amarra.js`, PWA                     |

Patch markers (do not remove): `registerRoutes`, `Close() error`, `<!-- cais:nav -->`, `// cais:live-views`.

## libgen-books domain

- `internal/libgen` is the only package that talks to the mirror. Search reads `index.php?req=` across the same mirror rotation as downloads (`mirrorBases`: BaseURL then `DownloadMirrors`); downloads go `ads.php?md5=` → `get.php?md5=…&key=…` (mirrors race in parallel, first signed link wins), dumps come from `/dbdumps/`.
- `internal/sources` chains providers for downloads (`LIBGEN_SOURCES`, default `libgen,annas`): the libgen handshake first, then `internal/annas` (md5 page → IPFS CID) over `internal/ipfs` (raced gateways). `FetchVerified` hashes the body and rejects an md5 mismatch; HTML payloads are rejected too, so a mirror error page never lands on disk as a book. `Chain.Resolve` walks every candidate URL through an accept callback (nil accepts all) — the web handler uses it to rewrite the mirror's `get.php` link to the file CDN URL a browser can fetch (the mirror now answers browser user agents with a dead nginx placeholder) and to skip a link the CDN reports as unsynced.
- The file CDN's "repositories may not be synchronized" 500 is `libgen.ErrNotSynced` (transient — the file syncs later). `download --retry` and the CLI `retry-failed` pause and retry it; `retry-failed` also falls back to a synced same-title copy (`pickAlternates`: Jaccard overlap of title words, ≥ `alternateTitleThreshold`) and clears the history row by recording a successful download. `--from` lines accept a pasted `http(s)://` URL for a copy fetched as-is; `download --no-verify` keeps a file whose md5 differs from the request and reports the real hash (`Result.MD5`).
- `internal/zlibrary` talks to the Z-Library JSON API (`LIBGEN_ZLIB_URL`, default `library-redirect.sk`): search now needs the account too (an anonymous `POST /eapi/book/search?message=` answers `Access denied`; the message rides in the URL, the body is just `{"page":N}`), login is form-encoded (`/eapi/user/login` → `user.remix_userkey` plus `downloads_today`/`downloads_limit`) and both search and `/eapi/book/{id}/{hash}/file` authenticate via the `remix_userid`/`remix_userkey` **cookie** (Bearer is rejected); a `Please login`, `Invalid credentials` or `Access denied` answer re-logins once, and the API's daily-limit refusal is the typed `ErrQuotaExhausted`. The 1lib.sk website itself is DiamWall-walled — never point the client there. `retry-failed` prefers a Z-Library hit whose md5 equals the requested one, else the closest same-format title match (`pickZlibBook`: word overlap with accents folded, one shared word accepted for single-word titles, container titles like subtitles admitted, same-author copies breaking ties), and verifies every download against the md5 the API reports. The web sidebar polls `GET /zlib/quota` (auth-required) through `web/static/js/zlib-quota.js`, and every search/history row carries a separate Z-Library button (`GET /download/zlib?md5=&title=` → resolve + 302 to the signed CDN file; every click is recorded in history, failures included, and a per-reader 10s cooldown plus a 10/min route limit keep a reload from burning the shared daily quota).
- `libgen.ad/book/<id>` record pages are metadata-only for anonymous users; `LIBGEN_COOKIE` only helps those pages.
- Tests never hit the network: fixtures in `internal/libgen/testdata/` and `internal/annas/testdata/`, HTTP via `httptest`, SQLite `:memory:`.
- The old single-file `libgen_books.sql` dump is gone; `dump` downloads the multi-part RAR, `import` reads a SQLite snapshot (columns matched by name).
- Web `/`, `/download`, `/downloads`, `/cover`, `/configuracoes` require a session. History is keyed by `(user_id, md5)`. Boot `LIBGEN_HISTORY_OWNER_EMAIL` claims leftover `user_id=0` rows. CLI/MCP stay local. `POST /configuracoes` changes the password, revokes sessions, and signs out.

## Amarra HTML

Handlers render HTML via `view.Write`:

```go
view.Write(w, r, h.views, view.Page{
  Layout: "app",
  Name:   "configuracoes",
  Data: map[string]any{
    "Title":     h.catalog.T("config.title"),
    "Site":      meta.ForRequest(h.site, r),
    "CSRFToken": csrf.TokenFromRequest(r),
    "Flash":     flashMsg,
  },
}, h.cfg)

// Validation — same page, status 422, `.Errors` on inputs
// Flash on redirect — cais cookie API only
flash.Set(w, "notice", "Saved!", cfg.CookieSecure())
http.Redirect(w, r, "/configuracoes", http.StatusSeeOther)
```

Pages define a content block plus kit tags `<.form>` / `<.input>` / `<.button>` / `<.flash />` / `<.locale-toggle />`.
Kit attributes interpolate: `<.stat label="Potência" value="{{ .Power }} kWp" />` renders `5 kWp`; a control action in an attribute value fails at boot.
Templates load once at boot (`view.Load`): `layouts/*.html`; `pages/*.html` plus `pages/*/*.html` — `pages/blog/post.html` is `view.Page{Name: "blog/post"}`; `partials/*.html` and `components/*.html` are **flat only** (a nested partial never loads), and an unknown `<.x>` fails at boot.
Designed 404: register `r.NotFound(handler)` in `internal/app/routes.go` — it also serves path params that fail to parse (`IntParam`, `StringParam`); render with `writeView(..., http.StatusNotFound)`.
Drive morphs `#amarra-main` by default — plain links/forms and `linkTo` need no attribute; opt out with `data-amarra-skip` (#31). Do not check `HX-Request`.
Session-state forms (login, signup, logout) must change the `data-amarra-shell` marker on `<body>` — the layout emits `auth`/`app` from `.Site.LoggedIn`. Drive compares it with the response and does a full navigation instead of leaving the signed-in page inside the anonymous shell (#249).
Fullbleed pages (own header/footer/sidebar, e.g. marketing landing): Drive only swaps `#amarra-main`, so page-owned chrome outside it goes stale on Drive navigation — keep that chrome **inside** `#amarra-main` (wrap the whole page; the layout emits no chrome for those pages via `ActiveNav`/a second layout, #66). Escape hatch: `data-amarra-skip` (#31).
Inline page scripts run on a full page load only — they do **not** re-run on a Drive morph into that page (idiomorph does not execute injected `<script>`, and the per-request CSP nonce makes re-running unsafe, #325). Put behavior that must survive Drive navigation in a static script loaded by the layout (`web/static/js/*.js`). A node with the same `id` in both responses is the same DOM node after a morph: JS listeners and expando properties survive, while `value`/attributes come from the new HTML and JS-only `data-*` attributes are removed. Do not use `dataset.ready` as an init guard — the morph deletes the attribute. Prefer event delegation on `document` registered once behind a `window` flag, or tear down before re-init (`removeEventListener`, `disconnect`, `cloneNode`); never re-run `addEventListener` on the reused node, and reinit on `amarra:morphed` only after teardown (#369).
Password fields: `<.password name="password" />` kit (eye toggle overlaid inside the field via `cais-password-wrap`; wired to `amarra-hook="password"`; `fieldPassword` stays as the Go form-builder path).
Shipped hooks: `bulk` (select-all: `amarra-hook="bulk"` + `data-amarra-bulk-all`/`-row`/`-bar`), `clipboard`, `dialog` (native `<dialog>` via `amarra-hook="dialog"` + `data-amarra-dialog-open`/`-target`/`-close`; `<.modal>` renders the target), `dropdown` (row actions: `amarra-hook="dropdown"` + `data-amarra-dropdown-button`/`-menu`), `nav` (re-sync active link after Drive morph: `amarra-hook="nav"` + `data-amarra-nav-on`/`-off` on the container), `password`, `reveal` (client show/hide, no Drive round-trip), `select` (search-by-default combobox: the native `<select>` stays for value/`required`/iOS but is clipped, and a trigger + filtered listbox is injected, writing the choice back and firing `change`; kit `<.select>`/`fieldSelect` emit `amarra-hook="select"` and bare `<select>` is auto-enhanced, while an explicit `amarra-hook` keeps it native; coarse pointers keep the OS picker; opt out with `data-amarra-select-search="false"`), `sidebar` (`amarra-hook="sidebar"` on the drawer button + `data-amarra-sidebar-target="#amarra-nav"`: toggles `data-amarra-sidebar-open` on the panel, `aria-expanded`, Esc and outside-click close), `theme` (`html.light` + `localStorage["amarra-theme"]`, per-element via `data-amarra-theme-key` / `-class` / `-color` / `-on-label` / `-off-label`).
The scaffold ships the toggle in the sidebar and the palette in CSS variables (`input.css`: `--amarra-ink`/`-foam`/`-copper`/`-tide`, `:root` dark + `html.light`), read by `tailwind.config.js` as `rgb(var(--amarra-*) / <alpha-value>)` — re-theme through the variables so every kit class follows both themes (#258). `tailwind.config.js` also scans the shipped kit inside the Go module (`shippedKitContent()` via `go list -m`); keep that entry or Tailwind prunes the kit-only utilities and input/button/flash render unstyled (#372).
Theme FOUC snippet belongs in the layout `<head>` before CSS:

```html
<script nonce="{{ .CSPNonce }}">
  try {
    if (localStorage.getItem("amarra-theme") === "light")
      document.documentElement.classList.add("light");
  } catch (e) {}
</script>
```

`view.Write` injects `.CSPNonce` into `map[string]any` data. Inline `<script>` needs `nonce="{{ .CSPNonce }}"`; unsigned inline is `CSP_SCRIPT_SRC='unsafe-inline'` (#263).

Parse bodies with `httpx.ParseFormOrJSON`.

## Auth, CSRF, flash

- Session middleware: `LoadSession` + `Flash` + `CSRF(cfg)`
- Protect routes: `middleware.RequireAuth("/login")` / `RequireAuthFunc`
- CSRF: double-submit cookie `cais_csrf` + form field or `X-CSRF-Token`
- Flash: **only** `flash.Set` + read via `flash.MessageFromRequest`
- Dev demo user (when seeded): `demo@example.com` / `password`

## New page / resource

```bash
amarra-cais g handler settings     # handler + test + web/templates/pages/settings.html + route
amarra-cais g page about           # HTML page only
amarra-cais g component input      # override a kit component with its shipped markup (--list shows them)
amarra-cais g resource bookmark --fields title:string,url:url,notes:text?
amarra-cais g model tag --fields name:string
amarra-cais g migration add_notes
amarra-cais g live counter         # WebSocket Live view + /live/counter
amarra-cais g stream chat --live   # chat with Live WS (SSE is the default)
amarra-cais g auth                 # if app was --blank/--minimal
amarra-cais db migrate
```

Or by hand:

1. Go test in `internal/handlers/`
2. HTML page in `web/templates/pages/`
3. Handler + route in `internal/app/routes.go`

## Commands

```bash
amarra-cais install          # npm + go mod tidy (+ Tailwind build)
amarra-cais dev              # air + tailwind watch
amarra-cais test             # go test ./...
make ci                     # test + lint + format-check
amarra-cais doctor [--mobile]
amarra-cais routes
amarra-cais db migrate | status | rollback | seed
amarra-cais jobs work | status
```

`GET /jobs` — localhost queue dashboard (heartbeats, retry/discard, prune, `?kind=`). Production: SSH tunnel.

## Do not

- Parse templates per request (`view.Load` once at boot)
- Use inline CSS (Tailwind classes)
- Mock the database (use SQLite `:memory:`)
- Grow files past ~500 lines without splitting
- Ship features without a headless test
