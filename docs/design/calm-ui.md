# Calm UI: how to (KIN-672, epic KIN-671)

Read this before you touch a component or a screen. Russian: [calm-ui.ru.md](calm-ui.ru.md). Values live in
`web/src/styles/tokens.css`; a sheet names a token, never a number or a colour (stylelint and `src/test` refuse them). Roles of colour and actions: [components.md](../brand/components.md).

**The idea:** the words carry the screen. Tone and space part things; a line, a badge, an icon or a second sentence stays
only if something is lost without it. The brand colours, the Honey main button and the shell do not change.

## Type

| Face | Token | For |
|---|---|---|
| Inter | `--font-ui` | The interface: everything by default |
| Source Serif 4 | `--font-display` | `h1` (`base.css`) and the agent's prose in a chat (`chat.css`). Nowhere else |
| JetBrains Mono | `--font-mono` | Code, commands, paths, keys. Never for ordinary labels or figures |

| Role | Compact (mouse) | Touch, Mini App | Token |
|---|---|---|---|
| `h1` | 24/32 | 32/40, phone 28/36 | `--size-h1` |
| `h2` | 16/24 | 24/32 | `--size-h2` |
| `h3`, section and card titles | 14/20 | 20/28 | `--size-h3` |
| Interface | 14/20 | 16/24 | `--size-ui` |
| Reading (chat, plan, Markdown) | 16/26 | 16/26 | `--size-read` |
| Meta | 12/18 | 12/18 | `--size-caption` |

- Always set a size with its `--leading-*`. A heading in Markdown has the reading size and is told by its weight.
- New text takes a size from the table. `--size-control` belongs to the control atoms, `--size-code` to code. `--size-compact`
  (14/20) and `--size-body` (16/24) ignore density and are legacy: leave them where they are, or use `--size-ui`.
- Three weights: 400 text and what is not chosen (`--weight-text`, `--weight-quiet`), 500 labels, buttons and titles in a list
  (`--weight-label`), 600 headings and what is chosen (`--weight-strong`, `--weight-heading`). Never two bold things in a row.
- Inter's digits differ in width: figures that change or stand in a column take `font-variant-numeric: tabular-nums`.

## Space

Steps: 4, 8, 12, 16, 24, 32, 48 (`--space-*`). By role:

| Between | Token | Value |
|---|---|---|
| Sections | `--gap-section` | 32 |
| A heading and what it heads | `--gap-head` | 8 |
| Paragraphs | `--gap-text` | 12 |
| Over and under a list row | `--row-pad` | 12 |
| Card padding, stack | `--card-pad`, `--stack-gap` | by density |

If two things look glued together, take the next step of space, not a line.

## Surfaces and lines

- Tone parts: the page and a dialog are `--bg`, a panel is `--surface`, a card is `--card-ground` (white on the page, Cream on
  a panel). A container painted `--surface` that holds cards sets `--card-ground: var(--bg)`; a card only reads it.
- Raw text (code, log, command, chip) lies in a well: `--well`, a veil seen on any ground. Never `--bg` for that.
- The workbench's header, rail and side panels lie on the page, only its centre is a panel; what waits is counted once, a figure in the menu (KIN-678). Panels have no shadow and no edge. Only what floats has `--shadow-float`; its edge is `--overlay-edge` (drawn on dark only).
- `.card` keeps `1px solid var(--border)`: the tones are close (decided by KIN-674; no task adds or removes it). A card
  inside a card loses it by itself, with its surface and padding (`.warn` and `.secret` keep their frame; a sheet that frames one
  restores `padding: var(--card-pad)`; a real object card inside `Card flat` is flattened too). `Section` (also `block`,
  `section-stack`) and `Card flat` have no frame, surface or line. `Section block` has no margin: put it in a grid or flex
  column, which gets `row-gap: var(--gap-section)` from `sections.css`.
- **A card is only** a decision, an input (the composer, a form in its own right) or a separate object that is opened, moved or
  removed as a whole. Anything else is a section: a heading, then its content. Never a card in a card.
- **List rows have no lines**: `--row-pad` parts them, the hover veil shows the row. A table of figures may keep `--border`.
- `--border` is a whisper (about 1.3:1) and never the only sign of a control: a field, the composer included, keeps
  `--field-edge` (3:1).
- A line that means something (a slider's track, the link between steps or tasks) is `--field-edge`, not `--border`.
- A panel or a tooltip has a clear edge, `1px solid transparent`: forced colours draw it. Keep it.

## Corners

One small scale for every density. A radius is always a token; a number in a sheet fails stylelint.

| Token | px | For |
|---|---|---|
| `--radius-sm` (`--radius-xs` is its old name) | 4 | Badge, chip, tag, checkbox, menu item, tooltip, inline code |
| `--radius` (`--radius-action`, `--radius-field`) | 6 | Button, field, tab, segmented track, a row that is a target |
| `--radius-lg` (`--radius-surface`) | 8 | Card, popover, menu, message, block of code |
| `--radius-xl` | 12 | Dialog, sheet, workbench panel, composer |
| `--radius-full` | round | Round by nature: avatar, any dot, radio, switch, spinner, chart mark; thin bars: track and fill of a meter, slider or progress, the mark of the current tab or row; a step's round mark or number, a stamp with one icon |

- No pills: anything that holds words or a count, and any button. Leave every other `--radius-full` as it is.
- Nested corners are concentric: inner = outer − the gap, `calc(var(--radius-xl) - var(--space-8))`. If that is under 4, use
  `--radius-sm`.

## Badges, words and icons

- **One badge per object**, for the state that matters most. A neutral state (queued, done, off) is plain muted text with its
  icon. A tone is only for "a person is needed" (warning) and a failure (danger). A count is a number, not a badge; one exception: what waits for the person, in the rail and the tab bar, is `--attention-text` (the brand's dark amber, its light one on dark) in `--weight-strong`, with no fill, and zero stays plain (KIN-678, KIN-686). Nothing else takes that colour.
- **One meta line per list row**: 12 px, `--muted` (4.5:1 in the Mini App too: `features/telegram/client.ts` nudges Telegram's hint colour; never on stacked fills), at most three facts. The rest is on the object's own page.
- **A hint is one line.** Longer help goes under a `Disclosure`. Do not repeat the heading in a sentence.
- **Icons**: in navigation, states and icon buttons; a tab is its word (KIN-676). Not beside `h1` (`PageHeading` takes none), section or card titles, or on every row of one kind.
- **Decided, do not reopen** (KIN-686): a row of tabs never wraps, it scrolls and fades (a project's tabs too); the board's last column is cut at the pane's edge, which says there is more; the failure card that asks a person to act is amber ("needs you"), the state badge of a failure is danger; phone lists part facts by a hairline.
- **One main button per screen** (`primary`), one per dialog. The rest are ordinary or ghost; rare actions go to the menu.

## Before the PR

1. Remove one thing: a line, a badge, an icon or a sentence.
2. No new sizes, weights, colours or radii; no `--radius-full` outside its row; no feature restyles an atom.
3. Still there: focus ring, 44 px on touch, contrast, reduced motion, EN + RU, roles and names. A state that lost its badge
   keeps its word.
4. `npx vitest run src/test <your files>`, typecheck, lint.
