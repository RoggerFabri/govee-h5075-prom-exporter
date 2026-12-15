# UI polish batch 2 — design (2026-12-15)

Three small changes agreed in conversation after batch 1 (zone colors, ticks, sticky
header, pinch zoom). All frontend-only; no Go, no config changes.

## Intent

The dashboard answers "what is the number" well and "is the house okay" only after
scanning every group. Batch 2 makes the health of the whole house readable from the
pill, keeps the theme sensible on first visit, and makes refresh liveness visible.

## Items

### 1. System theme on first load

`app.js:403` hard-falls-back to `dark` when no `theme` is stored. Change: when
nothing is stored, resolve from `matchMedia('(prefers-color-scheme: light)')`
(light → `light`, else `dark`), and follow live system changes **only while no
stored choice exists**. The moment the user toggles, `localStorage.theme` wins
forever (today's behavior after a toggle).

### 2. Aggregate health chip in the pill

The pill's `connectivity-indicator` dot is exporter connectivity only; stale and
never-seen sensors are per-card only. Add a `⚠ N` chip in the pill, shown only when
N > 0, where N counts cards whose status is `stale` or `never_seen`, excluding the
weather station (same rule as the group-header warning, app.js:197-227). Clicking the
chip scrolls to the first such card (`[data-room=…]`, smooth, block center) and gives
it a brief highlight. Recomputed on every render/refresh, same place the group
warning chips are computed. `role="status"` + aria-label with the room names.

### 3. Ticking relative time in the pill

`Last updated: 23:16:32` is frozen between refreshes, so a dead auto-refresh looks
alive. Replace the visible text with a ticking relative age (`now`, `45s ago`,
`12m ago`, then absolute clock past 60m), updated on a 5s interval; the absolute
time moves to the `title`/`aria-label`. The connectivity dot semantics are unchanged.

## Non-goals

Sparklines/history (separate project if wanted), pull-to-refresh, battery recolor
(already color-coded), collapse-all (deferred).

## Builder's left

Exact chip markup/CSS in the pill; tick interval constant; highlight class lifetime.
Everything above is settled.