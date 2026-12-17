# ADR-0012: Navigate in dtui, analyze outside it, mutate via dtctl

**Status:** Accepted · **Date:** 2026-07-14

## Context

Phases 1–3 shipped a large catalog, and every new request now lands on the
same question: does this belong in the TUI? [ADR-0011](0011-strictly-read-only.md)
fenced off mutation, but nothing fences *analysis*-shaped features
(correlation views, dashboard-like panels, config tooling). The Phase 4
asset list also raised whether pure configuration — settings, users,
groups — should even be readable here. Without a stated boundary, the web
UI's entire surface is a candidate backlog, which is exactly how a project
of this size gets out of hand.

## Decision

Separate navigation, analysis, and mutation. **dtui owns navigate and explore**: seeing what
exists (entities, topology, assets) and what is happening (signals,
problems). Management assets — settings included — stay in scope as
**read-only browsing** (list, describe, open): *reading* config is
exploring the tenant; authoring it is not. **Analysis takes place outside dtui**,
in the web UI (correlation, hypothesis testing, dashboards, notebooks) or
with an external agent. **dtctl owns mutate and automate.**

dtui is the navigation layer between the CLI and the web, and its job ends
when the user knows *which entity* and *which timeframe* matter. The standard
exits are `o` for the web UI (depth) and `c` for the equivalent
dtctl command (mutation, automation).
Supported views in the native terminal also offer `I` / `:investigate`:
a bounded, user-reviewed prompt to copy to an external agent. Inside that
preview, the user can select and confirm a local, allowlisted desktop URL
handler to prefill the prompt. dtui does not submit the prompt, run agents, grant credentials,
or perform the analysis. Copying or opening the handoff sends no telemetry.
Prompts ask recipients to retain `--client-context dtui-investigate:<target>`
(`copy` for clipboard handoffs) on dtctl follow-up queries. That context is
self-reported in dtctl's existing `dt-client-context` header; it measures
tagged follow-up queries, not handoffs or users. dtui's own queries use the
`dtui` context.

## Consequences

- Feature requests that are analysis in disguise are answered with a deep
  link, not a view.
- Asset views (Phase 4) ship as list / describe / open only — no config
  editors, diff tooling, or validation UIs.
- A view that cannot deep-link *and* command-echo is incomplete.
- Scope debates in review cite this boundary; overriding it is a new ADR.
- The full charter — audience, budgets, the feature gate, anti-goals —
  lives in [../design/vision.md](../design/vision.md).
