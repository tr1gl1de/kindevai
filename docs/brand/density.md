# Density (KIN-431)

Two densities, one set of tokens (`web/src/styles/tokens.css`). Russian: [density.ru.md](density.ru.md). How the atoms look: [components.md](components.md).

| Token | Comfortable (default) | Compact |
|---|---|---|
| `--control-h` (button, field, sort button height) | 44 px (`--tap`) | 32 px |
| `--size-control` / `--leading-control` (a control's text, KIN-485) | 16 / 24 px | 14 / 20 px |
| `--size-ui` / `--leading-ui` (interface text, KIN-567) | 16 / 24 px | 14 / 20 px |
| `--size-read` / `--leading-read` (chat, plans, Markdown) | 16 / 24 px | 16 / 24 px |
| `--control-pad-y` (a control's top and bottom padding, derived) | 9 px | 5 px |
| `--control-h-sm` (a small button, mouse only) | 32 px | 28 px |
| `--control-pad` (button side padding) | 16 px | 12 px |
| `--card-pad` | 16 px | 12 px |
| `--stack-gap` (form and card grid gap) | 16 px | 8 px |
| `--gap-section` / `--gap-head` / `--gap-text` (vertical rhythm, KIN-567) | 24 / 8 / 12 px | the same |
| h1 / h2 / h3 | 32 / 24 / 20 px | 24 / 20 / 16 px |

Rules:
- Turn it on with `data-density="compact"` on the root or on one section; the tokens cascade.
- Compact applies only on a mouse-and-keyboard device: `(hover: hover) and (pointer: fine) and (not (any-pointer: coarse))`. A touch laptop (any coarse pointer) and a phone keep 44 px targets.
- Never in the Telegram Mini App, also in Telegram Desktop with a mouse: the app sets `data-tg` on the root when launched from Telegram, and compact is scoped to `:root:not([data-tg])`.
- 32 px stays above the WCAG 2.5.8 minimum of 24 px; focus rings (drawn inside the box, negative offset) fit at 32 px and contrast does not change.
- Every control height reads `--control-h`: buttons, fields, tabs, the tab bar, segmented, switch, menu items, sliders, wizard steps, feedback rows, list rows, tree rows, folds, project links, the notice action.
- Deliberate exceptions that keep `--tap`: the touch-only rules in `base.css` and the `details-toggle` rule in `data-table.css` (already inside coarse/narrow media), the breadcrumb and notice-action widths, the 44 px hit-area pseudo-element of a check/radio (`controls.css`), the narrow-phone icon button and the learn-more summary padding (coarse/narrow media only).
- Headings: on viewports under 768 px h1 is 28 px (KIN-353); compact sets it to 24 px wherever it applies.
- Compact means rows over tiles and fewer nested cards: that is a layout choice of the page, not a token.
- Atoms read `--control-h`, `--control-pad`, `--card-pad` and `--stack-gap`, never a bare step, for these.
- A control is exactly `--control-h` tall (KIN-485, the KIN-489 note): its padding is `--control-pad-y` = (`--control-h` − `--leading-control`) / 2 − `--control-border`, redeclared in the compact block, and its text is the control step, so a compact button, field, tab or menu item is 32 px, not 42. A one-line select has its height set outright (Chromium ignores its line height).
- The gallery has a Density switch (Comfortable / Compact).
- The signed-in frames (`.shell`, `.workbench`) carry `data-density="compact"` (KIN-433); sign-in, setup and the Mini App stay comfortable.
- Opt-in: a card inside a card marked `card-section` becomes, in compact only (same media gate), a section of its parent: a divider, no frame, no lift; a tone like `warn` keeps its surface (`cards.css`).

## Radius by size (KIN-470)

The bigger the element, the bigger the radius; a corner inside another is the outer radius less the gap between them (concentric). Sources: Material shape scale, Apple HIG concentric corners.

| Token | Comfortable | Compact | For |
|---|---|---|---|
| `--radius-xs` | 4 px | 3 px | checkbox, chip |
| `--radius-sm` | 6 px | 5 px | state badges, menu items, tooltips, inline code, a focus ring on a row |
| `--radius` | 10 px | 8 px | fields, segmented tracks (`--radius-field`) |
| `--radius-lg` | 16 px | 12 px | cards (`--radius-surface`), popovers, messages, the composer |
| `--radius-xl` | 20 px | 16 px | dialogs, sheets, the shell's panels |
| `--radius-full` | pill | pill | buttons (`--radius-action`), tags, dots, avatars |

- Compact tiers follow the same media gate as the density tokens; a sheet names a token, never a number.
- A card inside a card: `--radius-sm`. The concentric value (`--radius-lg` less `--card-pad`) is 0 in both densities, and a square frame in a round one looks wrong, so the small tier is the floor.
- A dialog is portaled to `document.body` and takes the density of the section it was opened from (`ui/Dialog.tsx`, KIN-489); popovers, menus and tooltips mount in the body or in that dialog and carry the `data-density` of their trigger's block (`ui/overlayHost.ts`, KIN-573).
- A corner inside the composer or another frame: `calc(outer - gap)` (`chat.css`).
