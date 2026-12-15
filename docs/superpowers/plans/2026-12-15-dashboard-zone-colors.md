# Dashboard zone colors, dead-sensor treatment, numeric hierarchy — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the sensor dashboard's bars encode reading state instead of decorating with one gradient, make dead sensors read as dead (dash + "last seen … ago"), and give the numbers visual priority over their labels.

**Architecture:** Three frontend changes in `static/js/card-renderer.js` + `static/css/`, fed by one new Prometheus gauge (`govee_device_last_seen_seconds`) because nothing else exposes when a device was last seen. Frontend bundles are generated at Docker build time (`build-css.js`, `build-js.js`) and gitignored; verify visually against `mock_server.py`.

**Tech Stack:** Go + prometheus/client_golang (backend), vanilla JS string templates + CSS custom properties (frontend), Flask mock server (dev verification).

**Spec:** the three approved UX items from the 2026-12-15 review: (1) zone-colored bars, (2) dead-sensor treatment with last-seen, (5) numeric hierarchy.

## Global Constraints

- Bar fill colors come from CSS custom properties only (light and dark values in `static/css/_variables.css`); no hardcoded hex in JS.
- Zone boundaries use the values already served by `/config.js`: `TEMPERATURE_LOW_THRESHOLD`, `TEMPERATURE_HIGH_THRESHOLD`, `HUMIDITY_LOW_THRESHOLD`, `HUMIDITY_HIGH_THRESHOLD`, `BATTERY_LOW_THRESHOLD`.
- The pink→purple gradient stays as the accent identity (group chips, focus, refresh); it stops being the bar fill.
- Existing behaviour preserved: status chips, warning icons, `changed` flash, drag-drop, layout toggles, aria labels.
- Go tests run with `go test -race ./src`; frontend verified with `node build-css.js && node build-js.js` + `mock_server.py` screenshots.

## Review Focus

- A device that goes stale must keep its last-seen time visible (gauge not deleted on reset) and show `—`, not `-°C`.
- A device removed from `config.yaml` must lose its last-seen gauge label too, like status labels.
- `updateMetricValues` (the incremental DOM path) must apply the same zone class and value/unit split as the full-render path, or colors freeze at first paint.
- Weather-station cards (Open-Meteo) have no battery and no status; they must not get zone-low styling or a last-seen row.
- Placeholder (stale) bars render 0 width with a muted track, never a zone color.

---

### Task 1: Last-seen metric

**Files:**
- Modify: `src/main.go` (gauge declaration near the other gauges; `parseGoveeData`; `checkForStaleMetrics`; `loadKnownGovees` cleanup)
- Test: `src/main_test.go` (`TestParseGoveeData`, `TestCheckForStaleMetrics_ResetsOnce`, `TestUpdateAllDeviceStatuses_ConfigRemovalCleansStatus`)

**Interfaces:**
- Produces: gauge `govee_device_last_seen_seconds{name}` = Unix seconds of last advertisement; survives a stale reset; label deleted with the device's config removal.

- [ ] **Step 1: Write the failing tests** — extend the three named tests: after `parseGoveeData`, last-seen gauge ≈ now; after two `checkForStaleMetrics` runs, the gauge still holds the old timestamp; after `loadKnownGovees` without the device, the gauge label is gone.
- [ ] **Step 2: Run to verify red** — `go test ./src -run 'TestParseGoveeData|TestCheckForStaleMetrics_ResetsOnce|TestUpdateAllDeviceStatuses_ConfigRemovalCleansStatus'`
- [ ] **Step 3: Implement** — declare/register `deviceLastSeenGauge` with label `name`; set it in `parseGoveeData` next to `lastUpdateTime`; do NOT delete it in `checkForStaleMetrics`; delete the label in `loadKnownGovees` where status labels are cleaned.
- [ ] **Step 4: Run to verify green** — same command, plus `go test -race ./src`.
- [ ] **Step 5: Commit** — `feat(metrics): expose per-device last-seen timestamp`

### Task 2: Dead-sensor treatment

**Files:**
- Modify: `static/js/metrics-parser.js` (parse `govee_device_last_seen_seconds` into `rooms[name].lastSeen`), `static/js/card-renderer.js` (placeholder branch, stale footer), `static/css/_components.css` (last-seen row, dim)
- Test: none (string templates); verified in Task 5 screenshots.

**Interfaces:**
- Consumes: `deviceData.lastSeen` (Unix seconds), existing `buildRenderContext().isStale`.
- Produces: `.card .last-seen` element with humanized age ("4 min ago", "3 h ago", "2 d ago"); placeholder value `—` with no unit.

- [ ] **Step 1:** placeholder branch emits `<span class="value-num">—</span>` (no unit); stale cards get a `<div class="last-seen">Last seen …</div>` after the metrics block (desktop and mobile-compact paths).
- [ ] **Step 2:** CSS: `.last-seen` small, muted; `.card-stale` dimmed if not already.
- [ ] **Step 3:** weather cards excluded (no status, no lastSeen).

### Task 3: Zone-colored bars

**Files:**
- Modify: `static/css/_variables.css` (zone palette, light+dark), `static/css/_components.css` (`.metric.zone-* .progress` fills), `static/js/card-renderer.js` (`zoneClass(type, value)` helper; apply in `createMetricElement` and `updateMetricValues`)

**Interfaces:**
- Produces: `zoneClass(type, value)` → `zone-cold|zone-comfort|zone-hot|zone-dry|zone-damp|zone-batt-low|zone-batt-mid|zone-batt-ok|zone-unknown`.

- [ ] **Step 1:** palette vars: cold `#4aa8ff`, comfort `#3ecf8e`, dry `#ffb020`, hot `#ff5c5c` (dark theme slightly brighter variants).
- [ ] **Step 2:** mapping: temperature `<LOW` cold, `≤HIGH` comfort, `>HIGH` hot; humidity `<LOW` dry, `≤HIGH` comfort, `>HIGH` damp(=cold blue); battery `≤LOW` hot, `<25` dry, else comfort.
- [ ] **Step 3:** class on `.metric` div in both render paths; CSS overrides `--gradient-primary` fill per zone; unknown/placeholder track stays muted.

### Task 4: Numeric hierarchy

**Files:**
- Modify: `static/js/card-renderer.js` (`.metric-value` → `<span class="value-num">` + `<span class="value-unit">`; `updateMetricValues` child-node handling), `static/css/_components.css`

**Interfaces:**
- Produces: value text node only inside `.value-num`; unit in `.value-unit` (smaller, ~65% opacity).

- [ ] **Step 1:** split in `createMetricElement` (both branches) and `updateMetricValues` (compare/update `.value-num` text, keep unit span untouched).
- [ ] **Step 2:** CSS: `.value-num` tabular-nums, larger; `.value-unit` smaller, muted.

### Task 5: Build, verify, ship

- [ ] **Step 1:** `node build-css.js && node build-js.js`; start `mock_server.py`; screenshot light+dark, desktop+mobile in the user's browser; check stale card, zone colors, weather card.
- [ ] **Step 2:** commit frontend as `feat(ui): zone-colored bars, dead-sensor treatment, numeric hierarchy`; push; watch build green.
