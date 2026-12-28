# DESIGN.md — swarmnet "Ledger" design system

Source of truth: Paper file **"swarmnet — Brand Identity & Product Kit"**
(`app.paper.design/file/01MAZCTGXX7V9FQ1W6Y6YG7M1Q`, CREOVA Arsenal).
Token names below mirror the Paper tokens 1:1 (`--sn-*`).

## Mood

**Ledger.** Lot-card paper, iron-gall ink, a vermillion wax seal.
The brand says: every deal is a ledger entry; settlement is a stamp.

## Palette

| token | hex | role |
|---|---|---|
| `--sn-paper` | `#F6F2E8` | light ground (docs, marketing) |
| `--sn-paper-2` | `#ECE6D6` | light panel / hero field |
| `--sn-ink` | `#1B1E1B` | primary text / primary button |
| `--sn-ink-2` | `#3E453E` | secondary text |
| `--sn-mute` | `#7A7F76` | muted light text |
| `--sn-rule` / `-2` | `#D8D2C0` / `#C4BDA8` | hairlines |
| `--sn-seal` | `#C23B22` | **settlement only** — never decoration |
| `--sn-seal-soft` | `rgb(194 59 34 / 10%)` | seal tint field |
| `--sn-ok` | `#3F6B46` | ok/settled-on-light |
| `--sn-warn` | `#A97A1B` | pending |
| `--sn-err` | `#7E2418` | disputes / violations (oxblood) |
| `--sn-info` | `#3D5A80` | federation/relay |
| `--sn-dark` | `#151815` | console ground (ink board) |
| `--sn-dark-2` | `#1F241F` | console panel header |
| `--sn-on-dark` / `-2` | `#EFEBDD` / `#9BA096` | console text |
| `--sn-line-dark` | `#2E342E` | console hairlines |

## Type

- **Fraunces** — wordmark + display only. Italic Black (`900 italic`) for
  the wordmark; roman weights 600–900 for display. Never for UI.
- **Inter** — body/UI.
- **IBM Plex Mono** — labels (caps, +0.08em), data, audit lines.

Scale: 11/13/16/20/28/40/76. Tracking: display -0.02em, label +0.08em.

## Mark

`docs/assets/mark.svg` — lot card (ruled card, `#FFFDF8`, `#C4BDA8`
rule/lines) + vermillion seal strike at top-right. Below ~16px the card
body can go solid; the seal dot carries the mark.

## Rules

1. Vermillion `--sn-seal` = settlement/winner/settle events ONLY.
   Disputes and reputation penalties use oxblood `--sn-err`.
2. Dark surfaces exist only for ops/code contexts (console, terminal
   snippets). Brand surfaces are paper-light.
3. One intense color moment per surface — seal is it; nothing else
   competes.
4. Hairline borders over shadows; flat ledger cards, 4–8px radius.

## Console mapping (pkg/console/index.html)

dark board `--sn-dark`, panels `--sn-dark-2`, hairlines
`--sn-line-dark`, body `--sn-on-dark`, secondary `--sn-on-dark-2`.
Tags: default neutral tint; `settled`/`winner`/`neg-settle` → seal tint
+ vermillion text; `disputed`/`expired`/`declined`/`cancelled`/
`penalty`/`equivocation`/`rep-low` → oxblood tint + `#E89A8E`.
