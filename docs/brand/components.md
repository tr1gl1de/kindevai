# Component style (KIN-485, KIN-567)

How the atoms of `web/src/ui` look, set by the skill `frontend-design:frontend-design` inside the fixed frame: the brand
colours and concept (Honey, Cream, Charcoal, the comb, Kibi; KB `KIN-A-25`) and the KIN-411 shell do not change.
Russian: [components.ru.md](components.ru.md). Tokens: `web/src/styles/tokens.css`; sizes by density: [density.md](density.md).

## Direction (KIN-567)

Read this before a screen or a component is drawn. It names the roles; the tokens carry the values.

**What was wrong.** Buttons, fields, segments and quiet actions all wore the same thin dark outline, so nothing on a
screen was more important than anything else; the chosen row looked like the hovered one; the main button was dark on a
page and Honey in a dialog.

**The idea: the outline belongs to what you fill in.** A field is drawn with a line. An action is a filled shape. A quiet
action is a coloured word. A choice is a marked place on a track. The eye tells the four apart before it reads.
Honey is spent on two things only: the main action, as a full fill, and "you are here", as a light tint.

**Not changed by this or any later task:** the palette and the concept (Honey, Cream, Charcoal, the comb, Kibi), Nunito
Sans, the shell skeleton, WCAG 2.2 AA, 44 px on touch, Telegram's colours in the Mini App.

| Role | Rule | Tokens |
|---|---|---|
| Ground | The page behind everything. Nothing is written on it but the header and the status line. | `--bg` |
| Panel | A pane of the shell, a card, a menu. A pane and a card are flat; only what floats casts a shadow. | `--surface`, `--radius-surface` |
| Well | What takes input or holds raw text: a field, code, a log. | `--bg`, `--shadow-well` |
| Main action | One per page and one per dialog, Honey in both. No sheet but `tokens.css` sets `--primary*` (`direction.test.ts`). | `--primary*` |
| Ordinary action | A tonal pill, no outline: its words name it, so it needs no 3:1 edge (WCAG 1.4.11). | `--action-fill` |
| Quiet action (ghost) | A word in the link colour and the label weight: no fill, no frame. A veil under the pointer, the ring at the focus. Never inside a sentence: that is a link. | `--link`, `--state-hover` |
| Dangerous action | The only outlined action, in the danger colour; filled only where a dialog confirms it. | `--danger` |
| Radius | An action is a pill. A field and a segmented track have the corner of a control. A surface has the large corner. | `--radius-action`, `--radius-field`, `--radius-surface` |
| Interface text | 14 px in compact density, 16 px on touch and in the Mini App: names, facts, rows, hints. | `--size-ui`, `--leading-ui` |
| Reading text | 16 px in every density: chat, plans, Markdown, what a person writes to the agent. | `--size-read`, `--leading-read` |
| Hover | A light veil of the text colour. It says "this answers". | `--state-hover` |
| Selected | A Honey tint **and** a second sign: a bar at the leading edge in a list, the menu and the rail; a bar under a tab; a ring on a segment. | `--state-selected`, `--accent` |
| Focus | The 3 px ring, following the element's own corner. | `--focus` |
| Density | Compact where there is a mouse and a keyboard, comfortable elsewhere ([density.md](density.md)). A component reads the tokens and never asks which one it is in. | `--control-h` |

**A coloured bar at the leading edge means "selected".** New components do not use it for a status or for decoration; the
places that still do are moved by the screen tasks of KIN-566.

**A card or a section with a line?** One rule: a card is a thing that could be moved, opened or removed as a whole (a
task, a machine, a decision). Parts of one thing are sections: a heading and a hairline between them. So a card never
holds a card.

**Short pages in a tall pane (KIN-565).** Left as they are. A page starts at the top left of its pane, and the pane keeps
its height. The title then stays in one place when the person moves between tabs, and an action stays next to what it
acts on. We do not centre the page, pin its buttons to the bottom or shrink the pane, and nothing is added to fill the
space. The one part held at the bottom is a chat's composer, because the conversation grows towards it.

## Atoms

**Depth tells what a thing is.** The Honey key stands on a lip and goes down when pressed; a field is a well; only what
floats over the page casts a shadow; cards lie flat.

| Atom | Look | Tokens |
|---|---|---|
| Button | A pill. Primary: Honey on a 1 px lip (`--shadow-lip`). Secondary: a tonal fill, no outline. Ghost: a word in the link colour; an icon-only ghost keeps the text colour. Danger: an outline. Hover lays a veil of the text colour over the fill; a press moves it down by its lip. A toggle that is on (`aria-pressed`) has the tonal fill and a ring in `--border-strong`: it says "on", not "you are here", so it is not Honey. | `--radius-action`, `--action-fill`, `--shadow-lip`, `--lip`, `--state-*` |
| Input, select, textarea, combobox | An outlined well (`--shadow-well`) on the page colour with the corner of a control (`--radius-field`), never a pill: a pill is an action. A one-line select draws its own arrow; the edge darkens under the pointer; an invalid field gets an inner ring in the danger colour, so its size does not jump, and a `CanvasText` outline in forced colours. A textarea or a multi-line select keeps 8 px above its first line in any density; a one-line select sits on the `--control-h` floor with no padding (no fixed height that could cut its text). The chat composer has no well and keeps the body text size. | `--shadow-well`, `--control-pad-y`, `--size-control` |
| Checkbox, radio, switch | A small well; the mark and the dot scale in with the click (off with reduced motion); the switch thumb has a lip. | `--shadow-well`, `--shadow-lip` |
| Badge | A state stamp: `--radius-sm` corners, a tint of its tone (`--tint`) and no border, the icon in the full tone, the words in the text colour. Neutral keeps a hairline outline. Tags keep the pill. | `--tint`, `--radius-sm` |
| Tabs | One weight in every state; the current tab's mark is a 3 px rounded bar drawn by `::after`, grown from the middle, so a tab never changes size. The workbench's task tabs add the selected tint. | `--weight-label`, `--motion-base`, `--state-selected` |
| List rows | Hover is the state veil, visible on a card too; the current row takes the selected tint and the bar at its leading edge (`nav.css`: the menu, the rail, the work list, the project tree). Facts part at a hairline, the next fact's own start edge (it wraps with it), not at a middle dot. | `--state-hover`, `--state-selected`, `--accent` |
| Card | Flat: no shadow and no hover lift. | — |
| Menu, popover, dialog | The floating shadow and a frame in `--float-edge`: the hairline `--border` in light, `--border-strong` in dark, where shadows do not show. | `--shadow-float`, `--float-edge` |
| Tooltip | In reverse: the page colour on the text colour (14:1), a transparent frame that forced colours draw. | `--shadow-float` |
| Segmented | One track with the corner of a field; the chosen place takes the selected tint and a ring in the accent, the others are muted. A radio group for the keyboard and a screen reader; the dots are not drawn. | `--action-fill`, `--state-selected`, `--radius-field` |
| Headings | h1 weight 800, h2/h3 700, tracked tighter as they grow (`--tracking-h1/h2/h3`). | `--weight-*`, `--tracking-*` |

Rules:
- Shadows are inked with `--shadow-ink` (= `--terminal-bg`, the brand's darkest colour in both themes): no new colour.
  On the dark page they fade and the borders carry the shape.
- State veils mix the text colour into transparency, so they work on any fill and in Telegram's theme.
- A fill that is a mix (`--action-fill`, `--state-selected`) is listed in `contrast.test.ts` (`MIXES`), which computes the
  text on it over every ground, hovered too. A veil over a filled control is a `background-image` (`--state-hover-layer`).
- Badge tints are checked in `contrast.test.ts`: text 4.5:1 and icon 3:1 on the tint over `--bg`, `--surface`, `--warn-bg`, both themes.
- Unchanged and non-negotiable: focus rings (3 px, `--focus`), 44 px touch targets, contrast pairs, reduced motion.
