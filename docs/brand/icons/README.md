# Icons of Kindevai

One meaning, one icon. The app takes them from `web/src/ui/icons.ts` and `web/src/ui/ownIcons.ts`; the files here are made
from those two, so change the code, not the files.

| What | Where |
|---|---|
| Every icon with its meaning in Russian and English, its name in code and its sizes 24, 20 and 16 px | `contact-sheet-light.png`, `contact-sheet-dark.png` |
| What is where: each section with one sentence (Russian) | `what-is-where-ru-light.png`, `what-is-where-ru-dark.png` |
| Each icon as a file | `svg/` |
| The same, with search and examples | `make gallery`, page "Icons" |

Make them anew after a change, in `web/`: `node tooling/exportIcons.ts` (files), `node tooling/iconSheets.ts` (pictures).

## How they are drawn
- Base: [Lucide](https://lucide.dev), a 24 px grid, a line of 2 px in the files (1.5 px on screen at every size), round caps
  and joins.
- Ours, only where Lucide has nothing that fits: the states of an agent (the cell of our honeycomb), the runner and the states of
  a machine, the four levels of risk, the step of a plan and its dependency. They are original drawings; the machine family
  starts from Lucide's `server`.
- A state always has its word and its colour too. Icons do not move; work that goes on has the spinner, which respects reduced motion.
- The logo, the favicon and the Telegram pictures share this language (round lines, the cell) and are not part of the set.

## Licences
- Lucide: ISC, partly MIT (Feather). The notice ships with the app: `web/public/third-party-licenses.txt`. It applies to
  the files here as well.
- Our own drawings: the licence of this repository.

## Logos of other products
A logo is a trademark, whatever the licence of a drawing of it. Read on 15.12.2026:

| Product | What its owner allows | What we do |
|---|---|---|
| GitHub | Its own files, unchanged, in black or white, less prominent than ours, to show an integration: [GitHub logos](https://brand.github.com/foundations/logo) | Neutral icon and the name |
| Telegram | Its logos for "forward to Telegram" buttons and the like, if nobody takes us for Telegram: [Telegram logos](https://telegram.org/tour/screenshots) | The plane only on the sign-in button; elsewhere a neutral icon and the name |
| YouTrack (JetBrains) | Its own files under its brand guidelines; the site's terms ask for written consent: [brand assets](https://www.jetbrains.com/company/brand/) | Neutral icon and the name |
| Claude, Claude Code (Anthropic) | Only what Anthropic permits, in materials it approved beforehand: [trademark guidelines](https://www.anthropic.com/legal/trademark-guidelines) | Name only |
| Codex (OpenAI) | The logo only with permission and as its guidelines say: [brand guidelines](https://openai.com/brand/) | Name only |

To use a logo, take the file from its owner's page, check the rule again and write it down here.
