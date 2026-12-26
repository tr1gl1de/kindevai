---
paths:
  - "web/**"
---
# UI/UX rules — published guidelines, not our own inventions (owner, 24.11 and 14.12.2026)

Every rule names its source; the few that are only ours say "house". A UI change that no rule asks for needs a source of
its own in the PR, or it is not made.
WCAG 2.2 AA and the ARIA Authoring Practices bind; the others decide where those are silent, in this order: GOV.UK
(forms, words), Carbon and Primer (data, states), Nielsen (everything else), Apple HIG and Material (touch, phone). The
exceptions are at the end.
Visual design follows the skill `frontend-design:frontend-design`; precedence: `frontend.md`, "Design skill and precedence".
The reasons, the audit and the icon and font decisions: KB `KIN-A-35`, section 31.

**State and feedback**
- Show what is happening now, at once; a saved setting that can be tested is tested without being asked, and no two
  places on a page contradict each other. [Nielsen 1][n]
- Loading, empty, error and success states on every screen: skeletons or a spinner with `aria-busy` [Nielsen 1][n]; an error
  with a retry where trying again can help [Nielsen 9][n]. An empty state replaces the list with its filters, says what
  appears there and offers one action that works now. [Carbon][c-empty]
- A part that fails says so in its place; the rest of the page stays. Never an empty list for "could not read". [Primer][p-deg]
- Status = text + icon + colour, never colour alone. [WCAG 1.4.1][w], [Carbon][c-status]. Results are announced by
  `role="status"` without moving the focus. [WCAG 4.1.3][w]

**Errors and words**
- An error says what happened and what to do, with the link or button that does it. No "try again later" when trying
  again cannot help. [WCAG 3.3.3][w], [Nielsen 9][n]
- Codes, log lines and server sentences only as folded technical details with their `lang`. [NN/g][n-err], [WCAG 3.1.2][w]
- Plain words the person knows; none of our internal names. One word for one thing (glossary: KB `KIN-A-25`). [Nielsen 2, 4][n]
- No permission is not an error of the person: say who can do it. [GOV.UK][g-err]
- Every string via i18n (EN + RU); a button says what it does, in sentence case. [GOV.UK][g-btn]

**Forms**
- Visible label above the field; a placeholder may show an example, never stand for the label. A hint is one short sentence
  without links, under the field; longer help stands before the fields. [GOV.UK][g-text], [WCAG 3.3.2][w]
- Validate on submit, afterwards live; keep what was typed; the message names the field and stands next to it
  (`aria-invalid`, `aria-describedby`), with a count in `role="alert"`; the focus goes to the first wrong field.
  [GOV.UK][g-val], [WCAG 3.3.1][w], [WAI][wai]
- Correct `type`, `inputmode` and `autocomplete`. [WCAG 1.3.5][w]
- Do not disable the submit button for missing input, only while submitting. A control that waits for something else may be
  disabled when the text beside it says for what (`aria-describedby`). [GOV.UK][g-btn], [Primer][p-deg]
- Offer what we know or can generate (copy button, list to choose from) instead of asking to type it. [Nielsen 5, 6][n]
  Never ask twice for the same thing in one flow. [WCAG 3.3.7][w]

**Actions**
- One primary button per page or dialog. [GOV.UK][g-btn]
- What cannot work yet is not offered as the next step; offer the missing step. [Nielsen 5][n]
- Stopping or leaving is always in view, not only in a "…" menu. [Nielsen 3][n]
- Undo rather than confirm. Confirm only what cannot be undone: name the object and the consequence, buttons say what they
  do, the focus starts on the safe one. [NN/g][n-conf], [APG dialog][a-dlg]

**Keyboard, focus, structure**
- Semantic HTML first, ARIA only by an APG pattern. Everything works by keyboard; focus is visible and not covered;
  dialogs return it ([APG][a-dlg]). A skip link. [WCAG 2.1.1, 2.4.1, 2.4.7, 2.4.11][w], [APG][a]
- The focus goes to the page's heading on a route change. House: no standard covers client-side routing.
- Every screen passes `axe-core` in its tests (WCAG A and AA).
- Dragging always has a button that does the same. [WCAG 2.5.7][w]

**Phone and Telegram**
- Works from 320 px in one column without horizontal scroll. [WCAG 1.4.10][w]
- Touch targets 44 × 44 px; 24 × 24 is the floor for a mouse only. [HIG][h-btn], [WCAG 2.5.8][w]
- Tab bar: 3–5 destinations, icon and word, never actions. [HIG][h-tab], [Material][m-nav]
- Mini App: Telegram's theme colours (`--tg-theme-*`), both safe areas, its BackButton. [Telegram][tg]
- Respect `prefers-reduced-motion`. [WCAG 2.3.3, AAA][w]

**Text, colour and icons**
- Colours, sizes and spacing only from the tokens, in light and dark (`prefers-color-scheme`). House: `frontend.md`.
- Radius follows size (KIN-470): `--radius-xs/sm/radius/lg/xl` from the smallest control to the dialog; a corner inside another is
  the outer radius less the gap (concentric). The table: `docs/design/calm-ui.md`. [Material shape][m-shape]; concentric corners: Apple HIG, house
- Text contrast 4.5:1, parts of controls 3:1. [WCAG 1.4.3, 1.4.11][w]. Paragraphs: at most 75 characters a line [GOV.UK][g-lay],
  line height at least 1.5, never justified [WCAG 1.4.8, AAA][w]. Nothing below 12 px. [HIG: 11 pt][h-type]
- Icons come from one set (Lucide through `ui/Icon`), one meaning = one icon; a word stands beside it unless it is close,
  search, menu or an arrow. [NN/g][n-icon], [HIG][h-icon]
- Icons show what is where (KIN-375). An icon marks a **place** (a section, a tab, the head of its page, a button that leads
  there), a **kind of thing** in a mixed list, or a **state**; always the same one for the same meaning. [Nielsen 4][n],
  [WCAG 3.2.4][w]
  - Yes: "Waiting for you" has the tray in the menu, over the page and on its first tab; in its list the stamp, the barrier
    and the cross tell decisions, blockers and failures apart.
  - No: the same icon on every row of one kind, on every field, fact or heading of a card, in a link inside a sentence, or
    twice in a row (the way back over a title that has it). There the words alone are clearer. [HIG][h-icon], [NN/g][n-icon]
  - Neighbours differ by shape, not only by colour: `ui/icons.test.ts` compares them blurred at 16 px. [WCAG 1.4.1][w]
  - The icon alone only where there is no room (a narrow rail): the name stays in the link and shows at the pointer and the
    focus. [WCAG 4.1.2, 1.4.13][w]

**Where the sources disagree**
- *When to validate:* Carbon on blur, GOV.UK on submit. We follow GOV.UK: an error for an unfinished field disturbs.
- *Hint:* GOV.UK above the field, Carbon under it. We follow [Carbon][c-text]: the field stays next to its label.
- *Focus after a failed submit:* GOV.UK moves it to a summary, WAI to the first wrong field. We follow [WAI][wai]: our forms are short.
- *Touch target:* WCAG 24 px, HIG 44 pt, Material 48 dp. We take 44: it also meets WCAG 2.5.5 (AAA).
- *Form buttons:* GOV.UK and Carbon left on a page, Carbon right in a dialog. We do the same.
- *Submit button of an unfinished form:* Carbon disables it on short forms, GOV.UK does not. We follow GOV.UK.

[w]: https://www.w3.org/TR/WCAG22/
[a]: https://www.w3.org/WAI/ARIA/apg/patterns/
[a-dlg]: https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/
[wai]: https://www.w3.org/WAI/tutorials/forms/notifications/
[n]: https://www.nngroup.com/articles/ten-usability-heuristics/
[n-err]: https://www.nngroup.com/articles/error-message-guidelines/
[n-conf]: https://www.nngroup.com/articles/confirmation-dialog/
[n-icon]: https://www.nngroup.com/articles/icon-usability/
[g-err]: https://design-system.service.gov.uk/components/error-message/
[g-val]: https://design-system.service.gov.uk/patterns/validation/
[g-text]: https://design-system.service.gov.uk/components/text-input/
[g-btn]: https://design-system.service.gov.uk/components/button/
[g-lay]: https://design-system.service.gov.uk/styles/layout/
[c-empty]: https://carbondesignsystem.com/patterns/empty-states-pattern/
[c-status]: https://carbondesignsystem.com/patterns/status-indicator-pattern/
[p-deg]: https://primer.style/product/ui-patterns/degraded-experiences/
[c-text]: https://carbondesignsystem.com/components/text-input/usage/
[h-btn]: https://developer.apple.com/design/human-interface-guidelines/buttons
[h-tab]: https://developer.apple.com/design/human-interface-guidelines/tab-bars
[h-type]: https://developer.apple.com/design/human-interface-guidelines/typography
[h-icon]: https://developer.apple.com/design/human-interface-guidelines/icons
[m-nav]: https://developer.android.com/develop/ui/compose/components/navigation-bar
[tg]: https://core.telegram.org/bots/webapps#design-guidelines
[m-shape]: https://m3.material.io/styles/shape/shape-scale-tokens
