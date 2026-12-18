---
paths:
  - "web/**"
  - "**/*.ts"
  - "**/*.tsx"
---
# Frontend rules
- React + TypeScript strict mode; no `any` without a comment explaining why.
- The build output is embedded into the Go binary — keep bundles small, no heavy UI kits without approval.
- Must work inside Telegram Mini App webview and on phone widths.
- API types come from one shared module; do not hand-duplicate request/response shapes.
- Every user-visible string goes through i18next (`t("key")`): add the key to `web/src/i18n/locales/en.ts` and
  `ru.ts` in the same change; no hard-coded UI text. Test at least one screen in each locale.
- Features are organised by domain area (`web/src/features/<context>/`), mirroring the backend bounded contexts.
- Prefer established libraries (i18next, Testing Library, MSW) over custom helpers; justify new dependencies.
- Run the package's typecheck and tests for touched files before finishing.
- Visible UI changes move the screenshot baselines (KIN-155): check your screens with `make test-visual-quick
  SCREENS="…"`, but do not commit PNGs in the feature PR; after the merge, refresh them in one small PR with
  `make test-visual-pull` — workflow in `.claude/rules/testing.md`, "Visual regression suite".
- The UI is built bottom-up (KIN-330, KB `KIN-A-35`): tokens → atoms → molecules → organisms → screens. Every module of
  `web/src/ui` has its layer in `web/src/test/layers.ts`; a lower layer never imports a higher one, `ui/` never imports
  features, features place atoms but never restyle them. No screen writes a `<button>`, `<input>`,
  `<textarea>`, `<select>`, `<progress>`, spinner, badge or `target="_blank"` by hand: `layers.test.ts` names the atom to use.
- `type="password"` only for the password of a Kindevai account (`PasswordField`, with the account's name in the same form);
  any other secret is `ui/SecretField`: Chrome fills the panel's password into every password field (KIN-383,
  `test/passwordFields.test.ts`).
- Icons: `<Icon of={searchIcon} />`, shapes only from `ui/icons.ts` (Lucide, one import per icon, named by meaning) and
  `ui/ownIcons.ts` (ours, only what Lucide lacks: states of an agent and a machine, risk, plan step). Find one by its meaning:
  `make gallery`, "Icons". A new one goes into `gallery/iconCatalog.ts` too (EN + RU), then `node tooling/exportIcons.ts`
  in `web/`. `ui/icons.test.ts` refuses shapes drawn in a component and one shape for two meanings.
- Sizes 16 (in text, a badge), 20 (menu, button, tab) and 24 (page title); the line stays 1.5 px. An icon never has a name of
  its own: the text or the control beside it has it (`IconButton label`).
- Another company's logo is never drawn or added: a neutral icon and the name (`docs/brand/icons/README.md`).
- A page gets its section's icon by its address (`app/NavIcon.tsx` `placeIcon`, `features/settings/sections.tsx`): nothing to
  do in the page. A new tab names its own (`TabItem.icon`, `Tab icon`).
- reactbits.dev is an example of the look only. Its licence (MIT + Commons Clause) forbids redistributing the components,
  ported versions included, and this repo is public: never copy, port or install them.

## Design skill and precedence (KIN-475, owner 17.12.2026)
- Every new or reshaped UI component, screen and chat is designed with the skill `frontend-design:frontend-design`
  (load it before writing the markup and CSS). Atoms first (`web/src/ui`), then a visual baseline. If the skill is
  unavailable, stop and report it; never skip it silently. The PR body carries the line `design skill used: yes/no`
  (there is no PR template, so it is required here) for every PR that touches UI.
- Precedence, stated once (it covers `ux.md`, `docs/brand` and KB `KIN-A-25`):
  1. Fixed, never changed by the skill: the brand **colours** (palette and colour tokens), the brand **concept**
     (`docs/brand`, KB `KIN-A-25`) and the KIN-411 shell skeleton (frame with tabs, left grouped list, centre task
     page, right chat panel). The skill restyles the components inside these blocks, not the skeleton.
  2. Everything else (layout inside blocks, composition, typography, spacing, motion, component details) follows the
     skill. Where the skill and `ux.md` / the brand text disagree on these, the skill wins. Change the non-colour tokens
     in `web/src/styles/tokens.css` and the docs to match, never hard-code a value in a component; when tokens or brand
     docs change, sync KB `KIN-A-25` / `KIN-A-35` in the same task.
  3. Non-negotiable even over the skill: every `ux.md` rule that implements WCAG 2.2 AA or ARIA (axe), touch-target
     size, focus, `prefers-reduced-motion` and state feedback; EN + RU strings; sanitised untrusted agent output; no
     foreign brands, logos or assets; and the layering rules above. The skill cannot override these.
