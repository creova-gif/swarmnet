# DESIGN_SYSTEM_AUDIT — swarmnet (2026-12-28)

## Visual surface inventory
- `pkg/console/index.html` — the only rendered UI (embedded ops console)
- README/docs — presentation layer (markdown, GitHub-rendered)
- No Paper Design workspace exists for this repo; no marketing site.
  Brand surface = README + console.

## Console audit (Operate mode)
Strengths: coherent terminal aesthetic; real tables; tabular-nums;
state tags with semantic color (green result/winner, red penalty/
equivocation); full-width scrollable audit feed; `color-scheme: dark`
declared. This is a working ops tool, not a marketing surface.

Findings:
1. `main` grid is fixed 2-col — no `@media` collapse for narrow viewports
2. Sections render table heads even when lists are empty (`.empty`
   pattern exists — verify applied to every section)
3. No `prefers-reduced-motion` concern (no animation — correct restraint)
4. Timestamp/clock is text-only (fine); error banner `#err` has no role
   (`role="alert"` would help screen readers)
5. Color contrast: muted grays (#5b636e, #4a525c on #0b0d10) are below
   AA for body text — acceptable for secondary chrome but the audit
   feed body at #9aa3ae is borderline; bump audit text one step

## Verdict
Preserve the system — it matches the product (ops console, not slop).
Fixes = accessibility roles + responsive collapse + contrast bump.
No redesign warranted (per directive §4.3 preserve mature systems).
