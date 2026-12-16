# Density (KIN-431)

Two densities, one set of tokens (`web/src/styles/tokens.css`). Russian: [density.ru.md](density.ru.md).

| Token | Comfortable (default) | Compact |
|---|---|---|
| `--control-h` (button, field, sort button height) | 44 px (`--tap`) | 32 px |
| `--control-pad` (button side padding) | 16 px | 12 px |
| `--card-pad` | 16 px | 12 px |
| `--stack-gap` (form and card grid gap) | 16 px | 8 px |
| h1 / h2 / h3 | 32 / 24 / 20 px | 24 / 20 / 16 px |

Rules:
- Turn it on with `data-density="compact"` on the root or on one section; the tokens cascade.
- Compact applies only where there is a fine pointer (`@media (pointer: fine)`). A touch screen and the Telegram Mini App keep 44 px targets.
- 32 px stays above the WCAG 2.5.8 minimum of 24 px; focus rings and contrast do not change.
- Compact means rows over tiles and fewer nested cards: that is a layout choice of the page, not a token.
- Atoms read `--control-h`, `--control-pad`, `--card-pad` and `--stack-gap`, never `--tap` or a bare step, for these.
- The gallery has a Density switch (Comfortable / Compact).
