# ADR-0021: Render dashboard documents read-only in the terminal

**Status:** Accepted · **Date:** 2026-12-14

## Context

During an incident, an on-call operator connected through an SSH jump host
may need the team's saved service-health dashboard without leaving the
keyboard-driven investigation. A deep link requires a browser and breaks
that flow; `dtctl get dashboard` exposes the document as JSON, not as the
dashboard the team uses. Dashboard documents are user-authored assets with
their own layout, variables, and tile configuration, rather than curated
catalog views.

The choice of scope was informed by a scan of 163 dashboards on a
production-like tenant. Tile counts were:

| Tile kind | Count |
|---|---:|
| Markdown | 1,182 |
| Line charts | 957 |
| Single values | 920 |
| Tables | 520 |
| Bars | 385 |
| Donut / pie | 201 |

## Options considered

1. **Keep the status quo: list and deep-link.** This preserves the browser
   boundary but leaves the operator without the team's dashboard in the
   terminal workflow; `dtctl get dashboard` is JSON-only.
2. **Minimal v1: markdown, tables, single values, and a focused tile.** This
   would be smaller, but it would leave placeholders for most data tiles:
   line charts, single values, tables, and bars are among the most common
   measured kinds.
3. **Full terminal-grade coverage — chosen.** Render the common data
   visualization families in the terminal, prioritizing labels, values,
   trends, and useful comparisons over web-UI fidelity. Every data renderer
   retains a table fallback so incomplete settings or unknown visualizations
   remain inspectable.

## Decision

dtui renders dashboard documents as a bespoke, strictly read-only page. Data
tiles execute their generated DQL through the existing injected datasource
seam, with dashboard variables, tile timeframes, and effective filter
segments applied. JavaScript code tiles and code variables, Davis analyzers,
and prompt tiles are never executed; code variables use only their declared
default. Maps degrade to ranked tables, unknown visualizations fall back to
tables, and SLO tiles remain non-executing placeholders. The renderer is
terminal-grade, not presentation-grade: it favors useful labels, values, and
trends over web-UI fidelity.

The viewer cannot edit or save a dashboard. `o` hands off to the dashboard in
the web UI for full-fidelity rendering. This narrowly documents the bespoke
page as an exception to the catalog rule: a dashboard is a user-authored
document, not a curated `Spec`, like the problem and waterfall pages.

### Query budget

Dashboard documents are an explicit exception to ADR-0013's
one-primary-plus-one-enrichment rule because they are user-authored multi-query
documents. Their enforced budget is:

- At most one document request per load.
- At most ten query-variable executions per generation; variables beyond the
  budget use their defaults and show a visible notice.
- Tile queries run only for tiles intersecting the viewport plus one screen of
  lookahead.
- Dashboard markdown renders off the Update goroutine. A Goldmark preflight
  rejects token runs over 256 runes and applies a depth cap of 8 with a
  depth-weighted total-cost budget of 32 KiB; input beyond the shared complexity
  limit falls back to marked plain text. The byte budget is grid ≈
  lines×width×8 with a 4 KiB minimum and 16 KiB in zoom.
- Inline-image preparation separately bounds both output and source scanning
  to the render input limit plus 1 KiB of slack. A complete image is replaced
  only when its closing delimiter is inside that window; an unclosed candidate
  is scanned once, then the remaining source is reported as clipped. Original
  byte totals remain available for the truncation note.
- At most two Markdown renders run concurrently per dashboard, with the focused
  zoom tile first, then on-screen tiles, then offscreen tiles. A completed render
  may warm a suspended or cancelled dashboard's cache but never resumes it or
  dispatches more work.
- At most ten dashboard queries are in flight per generation, shared by
  variables and tiles. Tiles released together after a variable chain would
  otherwise load in many serial rounds. A refresh cancels the prior generation
  but can start new queries before the backend finishes canceling its requests.
- Refresh and auto-refresh re-query loaded tiles and pending/queued tiles that
  remain in range, plus unresolved query variables. Tiles waiting on those
  variables are scheduled as the variables resolve.

Changing the timeframe definition or global/dashboard segments re-resolves
already-resolved query variables and their dependents; selections are retained
when their values remain in the refreshed options, and All remains selected
only when explicitly chosen in the picker or supplied by a wildcard/empty
default. A plain refresh with unchanged scope does not rerun resolved variables.

### Document schema versions

The viewer supports dashboard document schema versions **19–22**; v22 was
observed live. The only observed differences in v22 are inside explore-tile
`queryConfig` (for example, `globalCommands` sort/limit and subquery `rate`),
which dtui does not read because it executes the generated tile `query`. The
parser fixture is version **22**. `ParseDashboardDoc` remains tolerant:
documents with versions outside this range are parsed best-effort rather than
rejected, and the viewer shows a visible notice that the schema is outside the
supported range. Per-tile versions such as `queryConfig.version` are
independent of the document version.
Tile type, query, input, base-query key, query settings, timeframe, and
segments, together with document default timeframes and segments, base-query
keys and queries, and variable key/type/input/multiple/default values are
query-affecting and decoded strictly. An unreadable tile is blocked; an
unreadable variable is marked and blocks dependent variables and tiles
transitively, while independent variables and tiles continue. A variable
definition without an identifiable key, unreadable document defaults, or
unreadable base queries fail document parsing. Presentation-only settings use
`decodeLenientInto` in `internal/tui/catalog/dashboard_decode.go` and decode
fail-soft. For supported document versions, dropped tile settings are counted
in a compact header notice; the zoomed tile also lists its dropped paths on one
dim line.

This decision supersedes the dashboard-tile-rendering clause in
[ADR-0014](0014-breadth-not-depth.md) and the corresponding vision and design
wording. It retains the strictly read-only constraint in
[ADR-0011](0011-strictly-read-only.md).

## Consequences

- The dashboard document parser and renderer live in the TUI layer; the
  catalog remains free of TUI dependencies.
- DQL tiles use ordinary read-only queries and the existing executor/source
  seam; API access remains outside `internal/tui`.
- Incomplete or unsupported web-dashboard features degrade visibly rather
  than executing code, mutating a document, or claiming visual equivalence.
- Future dashboard support should expand terminal-grade readability and
  synthetic regression coverage, not add editing or a second dashboard
  authoring surface.
