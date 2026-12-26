# Component style (KIN-485, KIN-567)

How the atoms of `web/src/ui` look, set by the skill `frontend-design:frontend-design` inside the fixed frame: the brand
colours and concept (Honey, Cream, Charcoal, the comb, Kibi; KB `KIN-A-25`) and the KIN-411 shell do not change.
Type, space, lines, corners and badges since KIN-672: [calm-ui.md](../design/calm-ui.md), which wins where the two differ.
Russian: [components.ru.md](components.ru.md). Tokens: `web/src/styles/tokens.css`; sizes by density: [density.md](density.md).

## Direction (KIN-567)

Read this before a screen or a component is drawn. It names the roles; the tokens carry the values.

**What was wrong.** Buttons, fields, segments and quiet actions all wore the same thin dark outline, so nothing on a
screen was more important than anything else; the chosen row looked like the hovered one; the main button was dark on a
page and Honey in a dialog.

**The idea: the outline belongs to what you fill in.** A field is drawn with a line. An action is a filled shape. A quiet
action is a muted word. A choice is a marked place on a track. The eye tells the four apart before it reads.
Honey is spent on two things only: the main action, as a full fill, and "you are here", as a light tint, in one place on a
screen. If everything chosen on a screen were Honey, nothing would be.

**Not changed by this or any later task:** the palette and the concept (Honey, Cream, Charcoal, the comb, Kibi), the
shell skeleton, WCAG 2.2 AA, 44 px on touch, Telegram's colours in the Mini App.

| Role | Rule | Tokens |
|---|---|---|
| Ground | The page behind everything. The workbench's header, rail and side panels lie on it; only the centre is a panel (KIN-678). | `--bg` |
| Panel | A pane of the shell, a card, a menu. Panes and cards are flat and told apart by tone (KIN-672): a card is the surface on the page and Cream on a pane; only what floats casts a shadow. One exception (owner, 18.12.2026): a chat's composer has a soft lift (its messages and suggestions are flat since KIN-677). | `--surface`, `--card-ground`, `--radius-surface`, `--shadow-lift` |
| Well | What holds raw text: code, a log. A veil, so it is seen on any ground, a card included (KIN-672). | `--well` |
| Field | A clean sheet: the surface's own ground and the lightest edge that keeps 3:1; the edge is stronger under the pointer and takes the focus colour in the focus. Disabled is a flat grey shape without an edge, its text muted. | `--surface`, `--field-edge`, `--action-fill` |
| Main action | One per page and one per dialog, Honey in both. No sheet but `tokens.css` sets `--primary*` (`direction.test.ts`). | `--primary*` |
| Ordinary action | A tonal shape, no outline: its words name it, so it needs no 3:1 edge (WCAG 1.4.11). | `--action-fill` |
| Quiet action (ghost) | A muted word in the label weight, the text colour under the pointer: no fill, no frame. A veil under the pointer, the ring at the focus. Never inside a sentence: that is a link. | `--muted`, `--state-hover` |
| Dangerous action | The only outlined action, in the danger colour; filled only where a dialog confirms it. | `--danger` |
| Radius | An action, a field and a segmented track have the corner of a control (6 px), a surface the next one (8 px). No pills (KIN-672). | `--radius-action`, `--radius-field`, `--radius-surface` |
| Interface text | 14 px in compact density, 16 px on touch and in the Mini App: names, facts, rows, hints. | `--size-ui`, `--leading-ui` |
| Reading text | 16/26 px in every density: chat, plans, Markdown, what a person writes to the agent. | `--size-read`, `--leading-read` |
| Hover | A light veil of the text colour. It says "this answers", the same on a button, a row, a folded line or a menu item. A control fades to one strength when it is disabled. | `--state-hover`, `--disabled-opacity` |
| Selected: the row a person is on | The one strong place on a screen: a Honey tint **and** a bar at the leading edge (a list, the menu, the project tree, search results). | `--state-selected`, `--accent` |
| Selected: what stands around that row | Neutral. The rail and an open task's tab: the ordinary fill and the name in strong. A page's tab: a bar in the text colour. A segment: a raised thumb; a toggle that is on: a plain sheet with a thin ring. In forced colours each gets a `Highlight` line. | `--action-fill`, `--weight-strong`, `--thumb`, `--shadow-thumb` |
| Link | In a sentence: the link colour, underlined. The title of a thing in a list or a table: the text colour in the label weight, underlined under the pointer and in the focus. A way on ("Show all"): the link colour without a line. The way back: muted. All in `base.css`. | `--link`, `--weight-label` |
| Amount | A column, a line, a share, a meter in its limits: calm grey, with 3:1 on its own pale track, which ends in a hairline of the same tone so that it is seen on the cream of a page or a dialog. Stale data is a hollow bar. Without data there is no bar, only the words (a dash in a table); a real 0 % is an empty track. Colour only when the value asks for a look (warning, danger) or the caption names it (the peak). | `--chart` |
| Rhythm | A section, a heading and what it heads, sentences and rows. A stack is parted by its gap alone; a card that only folds is one row tall. | `--gap-section`, `--gap-head`, `--gap-text` |
| Focus | The 3 px ring, following the element's own corner; inside a box that clips it, drawn inward by its width. | `--focus`, `--focus-ring` |
| Density | Compact where there is a mouse and a keyboard, comfortable elsewhere ([density.md](density.md)). A component reads the tokens and never asks which one it is in. | `--control-h` |

**A coloured bar at the leading edge means "selected"** and nothing else, drawn as a border or as an inset shadow (`leadingBar.test.ts`). A status is its tint,
icon and words; a quote or a group is indented by a neutral hairline of 2 px at most.

**The blocks of a page are sections** (KIN-486): a heading over its own hairline, `--gap-section` between them, no box.
One main thing per page comes first; what is read only now and then is folded. An empty list inside a
section is `EmptyState` with `mood="none"`: no frame, one line, one next step. A decision (a question, a plan, a merge)
wears `DecisionShell`: a quiet card, whose icon alone has the warning colour while it waits (KIN-677); the pull request card of the chat still has its own shell.

**Blocks of a busy page (KIN-643, `Section` of `ui/Card`).** Where a page gathers many topics (the Overview), the
sections are told apart by surface, not by more lines: `block` gives a section a surface of its own (a card's), and the
ones read now and then are folded rows of one surface (`section-stack`), parted by a rule. Nothing inside draws another
card.

| Part | Rule |
|---|---|
| What stays open | What is needed at once: what waits for the person, what failed, what runs now. It does not fold. |
| What folds | Figures, history and the state of things that are fine. Never removed, only folded. |
| Heading | The title is the button (`aria-expanded`, `aria-controls`); the whole row is its target, 44 px high at least. Shut content is `hidden`: out of the tab order and of the screen reader. |
| Summary | Right in the row of a shut block: what one learns without opening (a count, a figure, a state badge). Open, the body says it, so it goes: nothing is said twice and nothing moves when it changes. |
| Actions | Come with the body; a shut row holds only the title and the summary. |
| Attention | A block with a failure or something to decide opens by itself; once open it is not shut under the reader. A person's choice to shut it is kept, and the summary of the shut row still says it. |
| Memory | The choice is kept in this browser per person (`kindevai.section.*`), read before the first paint. |
| Empty | The summary says so ("0 events"); the body holds `EmptyState` with `mood="none"`. |

`ui/Disclosure` stays for a thing that opens inside a form, a card or a sentence's neighbourhood.
Sources: [NN/g, progressive disclosure](https://www.nngroup.com/articles/progressive-disclosure/),
[NN/g, accordions](https://www.nngroup.com/articles/accordions-complex-content/),
[APG, accordion](https://www.w3.org/WAI/ARIA/apg/patterns/accordion/).

**A card or a section with a line?** One rule: a card is a thing that could be moved, opened or removed as a whole (a
task, a machine, a decision). Parts of one thing are sections: a heading and a hairline between them. So a card never
holds a card.

**Short pages in a tall pane (KIN-565).** Left as they are. A page starts at the top left of its pane, and the pane keeps
its height. The title then stays in one place when the person moves between tabs, and an action stays next to what it
acts on. We do not centre the page, pin its buttons to the bottom or shrink the pane, and nothing is added to fill the
space. The one part held at the bottom is a chat's composer, because the conversation grows towards it.

## Atoms

**Depth tells what a thing is.** A button is flat (KIN-673); a field is a clean sheet with a light edge; what is on lies raised on its track; only what
floats over the page casts a shadow; cards lie flat, but for the chat's composer (`--shadow-lift`).

| Atom | Look | Tokens |
|---|---|---|
| Button | The corner of a control, flat. Primary: Honey. Secondary: a tonal fill, no outline; the actions of a list's rows are all secondary, the order says what comes first. Ghost: a muted word, the text colour under the pointer, an icon alone the same. Danger: an outline. Hover lays a veil of the text colour over the fill, a press a stronger one; nothing moves. A toggle that is on (`aria-pressed`) is a plain `--surface` sheet with a thin ring in `--field-edge`; buttons side by side (`.button-track`) have no track; the workbench's panel switches are plain, the panel itself shows that it is open (KIN-678). | `--radius-action`, `--action-fill`, `--field-edge`, `--state-*` |
| Input, select, textarea, combobox | A clean sheet with a light edge and the corner of a control (`--radius-field`). A one-line select draws its own arrow (in forced colours the browser's comes back); the edge darkens under the pointer; an invalid field gets an inner ring in the danger colour, so its size does not jump, and a `CanvasText` outline in forced colours. A textarea or a multi-line select keeps 8 px above its first line in any density; a one-line select sits on the `--control-h` floor with no padding (no fixed height that could cut its text). The chat composer keeps the body text size. | `--field-edge`, `--control-pad-y`, `--size-control` |
| Checkbox, radio, switch | The field's ground and thin edge; on is `--control`, never Honey; the mark and the dot scale in with the click (off with reduced motion); the switch thumb is raised. | `--field-edge`, `--shadow-thumb` |
| Badge | A state stamp: `--radius-sm` corners, a tint of its tone (`--tint`; the warning has a ground of its own, `--warn-tint`) and no border, the icon in the full tone, the words in the text colour. Neutral, information and good have no tint: the icon and muted words. A tag is a dot and its words. | `--tint`, `--warn-tint`, `--radius-sm` |
| Tabs | One weight in every state; the current tab's mark is a 3 px rounded bar in the text colour drawn by `::after`, grown from the middle, so a tab never changes size. The workbench's task tabs: the ordinary fill and the name in strong. | `--weight-label`, `--motion-base`, `--action-fill` |
| List rows | Hover is the state veil, visible on a card too; the current row takes the selected tint and the bar at its leading edge (`nav.css`: the menu, the work list, the project tree). Facts part at a hairline, the next fact's own start edge (it wraps with it), not at a middle dot. | `--state-hover`, `--state-selected`, `--accent` |
| Card | Flat: no shadow and no hover lift (a chat's composer: `--shadow-lift`). | `--shadow-lift` |
| Menu, popover, dialog | The floating shadow and a frame in `--float-edge`: the hairline `--border` in light, `--border-strong` in dark, where shadows do not show. While a dialog has more below, its foot has a border and a soft shade. | `--shadow-float`, `--float-edge` |
| Tooltip, notice (toast) | In reverse: the page colour on the text colour (14:1), a transparent frame that forced colours draw. The notice line under the header is part of the frame: a hairline, no shadow. | `--shadow-float` |
| Segmented | A faint well with the corner of a field and tight places; the chosen place is a raised thumb with its word in strong, the others are muted. A radio group for the keyboard and a screen reader; the dots are not drawn. A place that is closed for now can still be reached and says why. `fill` spans the row with tight places: three words fit a phone 320 px wide, and with enlarged text they take more lines. | `--well`, `--thumb`, `--shadow-thumb`, `--radius-field` |
| Headings | h1 in Source Serif 4 (`--font-display`); h1–h3 weight 600, h4–h6 the interface's size in 600, tracked by size (`--tracking-h1/h2/h3`). | `--weight-*`, `--tracking-*` |
| Weight | A role, never a number: stylelint refuses numbers and `bold`. Running text and the ones not chosen 400, labels 500, what is strong and headings 600. | `--weight-text`, `--weight-quiet`, `--weight-label`, `--weight-strong`, `--weight-heading` |
| Signs | A sort, a change of a figure, a state of a step and a field's error are icons of `ui/icons.ts` with the same meaning in words (seen or for a screen reader), never a typed or CSS symbol. A field's error is `ui/FieldError`. | `ui/icons.ts` |
| Stages (`ui/StageTrack`) | One line, no card: a full dot for a passed stage, a thick ring and the name in the label weight for the current one, an empty dot and a dashed line ahead. “Needs you”, a failure and a stop take the state's own icon and a word. In a narrow place only the current name is seen. In a list row (`compact`): five segments and “3/5 · Work”. | `--accent`, `--field-edge` |
| Links (`ui/RelationTree`, `ui/RelationCount`) | One hairline down the left with this task on it: parent and blockers above, what it blocks, subtasks and related ones below. A task is one dot (empty, half, full), its id and a short name; the state is written out only for a warning or a failure. A long kind folds to five, but a warning or a failure is never folded away. In a list row: an icon and a number. | `--field-edge`, `--control-h` |

Feeding the links (`ui/RelationTree`, `ui/RelationCount`) and the stages:
- The API's link `kind` is the shown task's own role, so the family turns over: `parent` → `subtasks`, `subtask` → `parent`, `blocked_by` → `blockedBy`, `relates` → `related`.
- `RelationNode.id` is read by people: take `LinkedIssue.key`, not `LinkedIssue.id`. `LinkedIssue` knows only `done`: derive `tone` and the translated `state` from it.
- The count takes the summary as it comes: `<RelationCount {...card.relations} />`.
- An unknown stage draws no track, an unknown state reads as ordinary work: the atom guards both.

Rules:
- Shadows are inked with `--shadow-ink` (= `--terminal-bg`, the brand's darkest colour in both themes): no new colour.
  On the dark page they fade and the borders carry the shape.
- State veils mix the text colour into transparency, so they work on any fill and in Telegram's theme.
- A fill that is a mix (`--action-fill`, `--state-selected`) is listed in `contrast.test.ts` (`MIXES`), which computes the
  text on it over every ground, hovered too. A veil over a filled control is a `background-image` (`--state-hover-layer`).
- Badge tints are checked in `contrast.test.ts`: text 4.5:1 and icon 3:1 on the tint over `--bg`, `--surface`, `--warn-bg`, both themes.
- A label of a group is a caption in the label weight, in sentence case: never capitals or letter spacing.
- Running text takes `--width-text` (at most 75 letters a line); in Markdown a block of code and a table may be wider
  (`--width-form`).
- Every field's placeholder is `--muted` at full strength (`contrast.test.ts`).
- A dialog's scrim is `--scrim`. A tag's dot has a `--field-edge` ring: its colour is stored by a person and is one for
  both themes.
- Unchanged and non-negotiable: focus rings (3 px, `--focus-ring`, `--focus`), 44 px touch targets, contrast pairs, reduced motion.
