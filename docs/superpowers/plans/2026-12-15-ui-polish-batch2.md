# UI Polish Batch 2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the dashboard's pill carry whole-house health and live refresh liveness, and make first-visit theme follow the OS.

**Architecture:** Three small pure-logic helpers in new `static/js/*-utils.js` files (concatenated into `static/app.js` by `build-js.js`, globals in browser, `module.exports` guard for node tests), wired into the existing render pass in `static/js/app.js`. A `node --test` gate covers the helpers; browser relay covers wiring.

**Tech Stack:** Vanilla JS (no bundler, no deps), `node --test`, existing mock_server.py + browser relay for verification.

**Spec:** `docs/superpowers/specs/2026-12-15-ui-polish-batch2-design.md`

## Global Constraints

- No new dependencies; no Go changes; no config.yaml changes.
- New browser files must be added to the `jsFiles` order list in `build-js.js` (before `static/js/app.js`); they are plain scripts with global function declarations plus a trailing `if (typeof module !== 'undefined') module.exports = { … };` guard so `tests/js/*.test.js` can `require` them.
- JS tests live in `tests/js/`, run by `node --test tests/js/`; the gate is added to the Makefile (`test-js`) and to both image-build workflows before the "Build frontend assets" step.
- Existing code style: `const`/arrow functions, 4-space indent, single quotes.

## Review Focus

- A stored theme must win over the system preference in both directions, and a live system change must not override a stored choice. — pinned by `resolveInitialTheme` tests (Task 3) + browser check (Task 4).
- The health chip must ignore the weather station even when stale, must include never-seen sensors, and must be absent (not zero-count) at N=0. — pinned by `staleRoomNames` tests (Task 2).
- Relative time boundaries: <5s `now`, <60s seconds, <60m minutes, ≥60m absolute clock; a backgrounded tab must re-tick on return. — boundary tests (Task 1) + browser check (Task 4).
- Clicking the chip when the target room's group is collapsed must expand the group before scrolling, and the scrolled card must flash briefly. — browser check (Task 4).

---

### Task 1: Ticking relative timestamp

**Files:**
- Create: `static/js/time-utils.js`
- Create: `tests/js/time-utils.test.js`
- Modify: `build-js.js` (jsFiles list), `Makefile` (test-js target), `.github/workflows/govee-h5075-prom-exporter-arm64v8.yml` and `-amd64.yml` (test-js step)
- Modify: `static/js/app.js:15-27` (`formatLastUpdate`/`updateTimestamp`), `static/js/app.js:400-420` (DOMContentLoaded init)

**Interfaces:**
- Produces: `formatRelativeAge(ageMs: number) -> string | null` in `time-utils.js` (`'now'`, `'45s ago'`, `'12m ago'`, `null` past 60 minutes); exported via module.exports guard.
- Consumes: nothing from other tasks.

- [ ] **Step 1: Write the failing test** `tests/js/time-utils.test.js` requiring `../../static/js/time-utils.js`: `formatRelativeAge(0) === 'now'`, `(4999) === 'now'`, `(5000) === '5s ago'`, `(59999) === '59s ago'`, `(60000) === '1m ago'`, `(3599000) === '59m ago'`, `(3600000) === null`.

- [ ] **Step 2: Run to verify failure** — `node --test tests/js/` → FAIL, cannot find module.

- [ ] **Step 3: Implement `time-utils.js`** with `formatRelativeAge` (floor seconds/minutes) and the module.exports guard.

- [ ] **Step 4: Run to verify pass** — `node --test tests/js/` → PASS (7 assertions).

- [ ] **Step 5: Add the gate** — `build-js.js` jsFiles: insert `'static/js/time-utils.js'` as the FIRST entry of the array (Tasks 2-3 insert theirs the same way); Makefile: new `test-js:` target running `node --test tests/js/`, and `test:` (Makefile:64) gains a `$(MAKE) test-js` line before `go test -v ./...`; both workflows get a `- name: Run JS tests` / `run: node --test tests/js/` step after setup-node, before "Build frontend assets".

- [ ] **Step 6: Wire the tick in `app.js`** — module-level `let lastUpdateMs = Date.now();`. `updateTimestamp()` (app.js:23) sets `.last-update .timestamp` text to `formatRelativeAge(Date.now() - lastUpdateMs)` falling back to `formatLastUpdate()` when null, and sets `.last-update` `title` to `Last updated: ${formatLastUpdate()}`. The fetch-success call at app.js:104 assigns `lastUpdateMs = Date.now()` immediately before calling `updateTimestamp()`; the DOMContentLoaded call at app.js:414 stays as-is. In DOMContentLoaded next to app.js:414 add `setInterval(updateTimestamp, 5000)` and `document.addEventListener('visibilitychange', () => { if (!document.hidden) updateTimestamp(); })`.

- [ ] **Step 7: Build + browser check** — `node build-js.js`; mock server; open page; pill shows `now` then ticks to `5s ago`; `title` holds the absolute clock.

- [ ] **Step 8: Commit** — `feat(ui): tick relative last-updated time in the pill`.

### Task 2: Aggregate health chip

**Files:**
- Create: `static/js/health-utils.js`
- Create: `tests/js/health-utils.test.js`
- Modify: `build-js.js`, `static/index.html:40-43` (pill markup), `static/css/_components.css` (chip styles), `static/js/app.js` (render pass ~lines 220-330, click handler)

**Interfaces:**
- Produces: `staleRoomNames(roomEntries: Array<{name: string, status: string, isWeatherStation: boolean}>) -> string[]` — names where `status` is `'stale'` or `'never_seen'` and `!isWeatherStation`, input order preserved; module.exports guard.
- Consumes: nothing from Task 1.

- [ ] **Step 1: Write the failing test** — `staleRoomNames([])` → `[]`; `[{name:'Hall',status:'active'}]` → `[]`; `[{name:'Utility',status:'stale'}]` → `['Utility']`; `[{name:'Attic',status:'never_seen'}]` → `['Attic']`; `[{name:'Outdoor',status:'stale',isWeatherStation:true}]` → `[]`; two mixed entries keep input order.

- [ ] **Step 2: Run to verify failure** — `node --test tests/js/`.

- [ ] **Step 3: Implement `health-utils.js`** + guard; add to `build-js.js` jsFiles.

- [ ] **Step 4: Run to verify pass** — `node --test tests/js/`.

- [ ] **Step 5: Markup + CSS** — in `index.html` insert between the `.last-update` span and the layout button: `<button class="health-chip" id="health-chip" hidden type="button"></button>`; `_components.css`: `.health-chip` amber pill matching `.group-stat-warning` colors (background `rgba(var(--warning-rgb)…)`, radius, padding, cursor pointer, `role`/`aria` set in JS), `[hidden]` keeps `display:none` (browser default already does; ensure `display` isn't overridden).

- [ ] **Step 6: Wire count + click in `app.js`** — module-level `let lastStaleRooms = []` and `let lastStaleGroup = {}` (room → group name, from `groupedRooms` build at app.js:124-130). In the render pass after `roomsInGroup` is known per group (loop at ~222), collect entries and call `staleRoomNames`; after `container.innerHTML` update (~273) and in the values-only branch, set chip text `⚠ ${n}`, toggle `hidden`, `aria-label` = `N stale or offline sensors: <names>`, `title` same; store `lastStaleRooms`/`lastStaleGroup`. Click handler on `#health-chip`: first name → if `!isGroupExpanded(group)` do `expandedGroups.add(group); saveExpandedState();` then re-run the render entry function; `document.querySelector('[data-room="NAME"]')` → `scrollIntoView({behavior:'smooth', block:'center'})` + add class `card-flash`, `setTimeout` remove after 1200ms; `_components.css` `.card-flash` animation (outline pulse 1.2s).

- [ ] **Step 7: Build + browser check** — mock (stale: Utility; never-seen: Garage, Guest Room): chip shows `⚠ 3` with exactly those rooms in the aria-label; click jumps + flashes + expands the group when collapsed; chip carries `hidden` before first fetch completes. The N=0 hidden branch is pinned by the unit tests, not by the browser.

- [ ] **Step 8: Commit** — `feat(ui): aggregate stale-sensor chip in the header pill`.

### Task 3: System theme on first load

**Files:**
- Create: `static/js/theme-utils.js`
- Create: `tests/js/theme-utils.test.js`
- Modify: `build-js.js`, `static/js/app.js:399-404` (DOMContentLoaded theme init)

**Interfaces:**
- Produces: `resolveInitialTheme(storedTheme: string | null, systemPrefersLight: boolean) -> 'light' | 'dark'` — stored `'light'`/`'dark'` wins; else light when `systemPrefersLight`, else dark; module.exports guard.

- [ ] **Step 1: Write the failing test** — `('dark', true) === 'dark'`; `('light', false) === 'light'`; `(null, true) === 'light'`; `(null, false) === 'dark'`.

- [ ] **Step 2: Run to verify failure** — `node --test tests/js/`.

- [ ] **Step 3: Implement `theme-utils.js`** + guard; add to `build-js.js`.

- [ ] **Step 4: Run to verify pass** — `node --test tests/js/`.

- [ ] **Step 5: Wire in `app.js`** — DOMContentLoaded: `const mq = matchMedia('(prefers-color-scheme: light)'); document.documentElement.setAttribute('data-theme', resolveInitialTheme(localStorage.getItem('theme'), mq.matches));` then `mq.addEventListener('change', e => { if (!localStorage.getItem('theme')) document.documentElement.setAttribute('data-theme', resolveInitialTheme(null, e.matches)); });` (`toggleTheme` already stores on manual toggle, so the guard holds after first click).

- [ ] **Step 6: Commit** — `feat(ui): follow system color scheme until the user picks a theme`.

### Task 4: Whole-batch browser verification

**Files:** none (verification only).

- [ ] **Step 1:** `node build-css.js && node build-js.js && node --test tests/js/` all green.
- [ ] **Step 2:** mock server + relay tab: pill ticks (`now` → `5s ago`), health chip count matches the stale/never-seen cards in mock config, click expands a collapsed group + flashes the card, `page.emulateMediaFeatures([{name:'prefers-color-scheme',value:'light'}])` with `localStorage.theme` cleared yields light theme and a stored `dark` still wins after toggle.
- [ ] **Step 3:** screenshots in the handoff message; commit nothing (no changes expected). If a fix is needed, it belongs to the owning task's files and gets its own commit.