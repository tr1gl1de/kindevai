# Component style (KIN-485)

How the atoms of `web/src/ui` look, set by the skill `frontend-design:frontend-design` inside the fixed frame: the brand
colours and concept (Honey, Cream, Charcoal, the comb, Kibi; KB `KIN-A-25`) and the KIN-411 shell do not change.
Russian: [components.ru.md](components.ru.md). Tokens: `web/src/styles/tokens.css`; sizes by density: [density.md](density.md).

**Idea: a workbench.** Depth tells what a thing is. A key stands on a lip and goes down when pressed; a field is a well;
only what floats over the page casts a shadow; cards lie flat. The one bold element is the Honey primary key.

| Atom | Look | Tokens |
|---|---|---|
| Button | A key on a 1 px lip (`--shadow-lip`); the primary Honey key has a 2 px lip (`--shadow-lip-strong`). A press moves it down by `--lip` and the lip disappears. Hover lays a veil of the text colour over the fill. Ghost: no frame and no lip until the pointer comes; an icon-only ghost shows its frame on hover. | `--shadow-lip*`, `--lip`, `--state-hover-layer`, `--state-hover`, `--state-press` |
| Input, select, textarea, combobox | A well (`--shadow-well`) on the page colour; the edge darkens under the pointer; an invalid field gets an inner ring in the danger colour, so its size does not jump. | `--shadow-well`, `--control-pad-y`, `--size-control` |
| Checkbox, radio, switch | A small well; the mark and the dot scale in with the click (off with reduced motion); the switch thumb has a lip. | `--shadow-well`, `--shadow-lip` |
| Badge | A state stamp: `--radius-sm` corners, a tint of its tone (`--tint`) and no border, the icon in the full tone, the words in the text colour. Neutral keeps a hairline outline. Tags keep the pill. | `--tint`, `--radius-sm` |
| Tabs | One weight in every state; the current tab's mark is a 3 px rounded bar drawn by `::after`, grown from the middle, so a tab never changes size. | `--weight-label`, `--motion-base` |
| List rows | Hover is the state veil, visible on a card too; facts part at a hairline, not at a middle dot. | `--state-hover` |
| Card | Flat: no shadow and no hover lift. | — |
| Menu, popover, dialog | A hairline frame and the floating shadow. | `--shadow-float` |
| Tooltip | In reverse: the page colour on the text colour (14:1), no frame. | `--shadow-float` |
| Segmented | The chosen segment takes a tint of the accent besides its 2 px ring. | `--tint` |
| Headings | h1 weight 800, h2/h3 700, tracked tighter as they grow (`--tracking-h1/h2/h3`). | `--weight-*`, `--tracking-*` |

Rules:
- Shadows are inked with `--shadow-ink` (= `--terminal-bg`, the brand's darkest colour in both themes): no new colour.
  On the dark page they fade and the borders carry the shape.
- State veils mix the text colour into transparency, so they work on any fill and in Telegram's theme.
- A rule that sets a text colour never sets a veil as its background (the contrast test checks pairs of real colours);
  a veil over a filled control is a `background-image` (`--state-hover-layer`).
- Unchanged and non-negotiable: focus rings (3 px, `--focus`), 44 px touch targets, contrast pairs, reduced motion.
