import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { bundleBudget, preloadOnlyNew } from "./tooling/bundleBudget.ts";
import { catalogueSplit } from "./tooling/catalogueSplit.ts";
import { chunkFileNames } from "./tooling/chunkNames.ts";
import { CORE_KEYS } from "./src/i18n/core.ts";

const preload = preloadOnlyNew();

// The build lands in dist/app, which the Go package `web` embeds into the Control Plane binary.
export default defineConfig({
  plugins: [
    react(),
    preload.plugin,
    // KIN-174: the first visit loads only the core strings (src/i18n/core.ts); pages but sign-in and Overview wait for
    // the rest of the catalogue (app/App.tsx).
    catalogueSplit({ core: CORE_KEYS, ungated: ["src/features/dashboard/OverviewPage.tsx"],
      // OverviewPage loads one notice as a page as well (KIN-297), the shell the context panel's card (KIN-271).
      // and the Overview's waiting card the alert texts (KIN-273), the header's Search the palette (KIN-283).
      // KIN-282: the setup reminder in the menu and the checklist on the Overview. KIN-442: the step-up prompt.
      // KIN-657: "/" loads the main chat as a page.
      gatedBy: ["src/app/App.tsx", "src/features/dashboard/HomePage.tsx", "src/app/StepUpHost.tsx", "src/app/AppShell.tsx", "src/app/Search.tsx", "src/app/SetupReminder.tsx", "src/features/setup/SetupBanner.tsx", "src/features/dashboard/OverviewPage.tsx", "src/features/dashboard/WaitingCard.tsx"] }),
    // KIN-161: the JS of a first visit (shell, sign-in, Overview, English catalogue), uncompressed. Measured 538 kB with
    // the KIN-158 dashboard (was one 882 kB chunk); React 19 + router + query + i18next alone are ~320 kB, so the
    // issue's 300 kB target needs a lighter framework (KIN-174). Raise only with a reason in the PR.
    // KIN-159: 570 kB — the task page's EN strings (header, timeline, statuses; ~5 kB) live in the eager catalogue.
    // KIN-174: 490 kB — measured 480.0 kB (was 561.6 kB): the EN catalogue's first-visit half is 26.5 kB instead of
    // 103 kB, and i18next-browser-languagedetector is gone. Preact/compat 11 cannot replace React: react-router 8 needs
    // React 19's useOptimistic. React 19 + react-dom + router + query + i18next stay ~350 kB.
    // KIN-190: measured 469.6 kB (was 489.4 kB) with the limit unchanged: the first visit no longer carries the pages'
    // hooks (feature `queries.ts` modules hold what the shell and Overview read) or their strings (core.ts).
    // KIN-284: measured 482 kB as written to disk, the lists of chunks to preload included (they were not counted before: the
    // same files were 495.8 kB then). react-dom is 228 kB of it, i18next 37, react-router 37, react-query 32.
    // KIN-359: 490.1 kB (+113 B, measured 490113 B): the one waiting count (useWaiting) with the Owner's failed connections, and "Show all N".
    // KIN-396: 490.14 kB (+13 B, measured 490126 B): the hybrid shell is the default, so its flag keeps the "classic" choice and the switch link.
    // KIN-542: +130 B (measured 490258 B) for the project chat's lazy chunks in the shell: preload maps, the right-panel hook and the chat-in-panel context.
    // KIN-536: +20 B for the three queue wait labels (task_overlap, migration_lane, task_slots) in EN and RU.
    // KIN-551: +26 B (measured 490296 B): the task header's pause/resume/interrupt wiring; the interrupt dialog is a lazy chunk.
    // KIN-428: +391 B for the task chat screen's route, its lazy chunk's preload map and the Back button's chat case.
    // KIN-539: +1 B over (measured 490751 B): the audit labels of the held-action kinds (core catalogue) and the run stream hook in the shell.
    // KIN-544: +470 B: the queue rows (also on the machine page) show a pin and a pause and read unknown waits; the actions, the stepper and the order calls are lazy chunks.
    // KIN-555: -3.07 kB (measured 488186 B): the Mini App's theme, safe-area and event code is a chunk fetched only on a Telegram launch (telegram/client.ts); limit = measured + ~100 B. +345 B (measured 488531 B) after merging dev and the client chunk's retry-and-reload guard (telegram/loadClient.ts).
    // KIN-564: +202 B (measured 488852 B): the shell flag keeps two sources (the tab's link choice, the menu's persisted one); the steps are a lazy chunk.
    // KIN-575: +179 B (measured 489076 B) for the Overview heading's way into the project chat; the entry itself, its
    // strings and the menu are lazy. Limit = measured + ~100 B.
    // KIN-598: -3.4 kB (measured 485641 B, was 489007 B): shared chunks are named by hash only and the core catalogue is
    // an object literal. Merging the small first-visit modules saved 3 kB more and was dropped: see
    // tooling/chunks.test.ts.
    // KIN-605: -6.2 kB (measured 479821 B, was 486016 B): the sign-in screens are a chunk of their own (features/identity/signedOutGate.tsx).
    // The Owner raised the ceiling of the first visit from 490 kB to 500 kB (22.12.2026). The limit is 2.5 kB under it and
    // holds a reserve for the UI tasks of epic KIN-566: lower it to the measured size when the epic ends (KIN-601).
    // KIN-643: +2.2 kB (measured 499609 B, was 497413 B): the Overview's blocks fold (ui/Card `Section`, the remembered
    // choice, the summaries in the headings). All of it is first-visit content; at the owner's ceiling of 500 kB.
    // KIN-643: -23.1 kB (measured 476467 B, was 499602 B): the Overview's folded blocks and first merge card are in its
    // second chunk (features/dashboard/details.ts, fetched at once under the skeleton), the classic frame's project tree
    // loads with the desktop column only. The limit is back where it was; the ceiling stays 500 kB.
    bundleBudget({ limit: 497_500, startup: ["src/features/dashboard/OverviewPage.tsx", "src/i18n/locales/en.ts?core"] }),
  ],
  build: {
    outDir: "dist/app",
    emptyOutDir: true,
    // No polyfill: browsers without modulepreload (Safari before 17) load the same files a little later.
    modulePreload: { polyfill: false, resolveDependencies: preload.resolveDependencies },
    // The CSP (default-src 'self') blocks data: fonts: tiny font subsets ship as files like the rest (KIN-161, KIN-164;
    // src/test/brand.test.ts).
    assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf|eot)$/.test(file) ? false : undefined),
    // KIN-174: the framework libraries every page needs form one chunk that keeps its hash between app releases, so a
    // returning browser re-downloads only the app code. Size of the first visit is unchanged.
    rolldownOptions: {
      output: {
        chunkFileNames,
        codeSplitting: {
          groups: [
            {
              name: "vendor",
              // KIN-284: what one page uses of them (the audit log's endless list) stays with that page.
              test: /^(?!.*\/(useInfiniteQuery|infiniteQueryObserver|useMutationState)\.js$).*\/node_modules\/(react|react-dom|scheduler|react-router|@tanstack\/query-core|@tanstack\/react-query|i18next|react-i18next|use-sync-external-store|cookie|set-cookie-parser)\//,
            },
            {
              // KIN-340: the parts every first visit loads anyway, in one file: 26 small files fewer, and 4.7 kB less of the
              // glue between them (484.1 -> 479.4 kB). Add only what the sign-in page, the shell or the Overview uses.
              name: "ui",
              // KIN-375: with the menu, its icons and those of the states: 1.4 kB less than a file for each (482.5 -> 481.1 kB).
              test: /(\/src\/ui\/(AuthHero|Avatar|Badge|BrandLogo|Button|Card|ContextPanelSlot|ExternalLink|Field|Icon|Input|Kibi|Progress|RelativeTime|Segmented|Skeleton|Spinner|coreErrors|feedback|form|format|intl|labels|notify|useFirstLoad|useHighlightNew|useMediaQuery|stale|motion\/(PageMotion|motion|useEnterMotion))\.tsx?|\/src\/app\/(NavIcon|NavLinks|navigation)\.tsx?|\/lucide\/dist\/esm\/icons\/(layout-dashboard|inbox|square-kanban|list-checks|folder|server|workflow|bot|settings|bell|shield-check|ellipsis|search|log-out|chevron-down|chevron-right|panel-right|external-link|check|info|circle-check|triangle-exclamation-point|circle-x)\.mjs)$/,
            },
            {
              // KIN-375: the icons of the sections and tabs, 5 kB for the pages that name them: a file for each would cost the
              // first visit more in lists of files to preload.
              name: "places",
              test: /\/lucide\/dist\/esm\/icons\/(flag|plug|send|users|globe|database|wrench|clipboard-list|hourglass|stamp|construction|book-bookmark|ticket|sliders-horizontal|scale|activity|gauge|key-round|map|list-tree)\.mjs$/,
            },
          ],
        },
      },
    },
  },
  server: {
    proxy: { "/api": `http://127.0.0.1:${process.env.KINDEV_PORT ?? "8080"}` },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
    // KIN-82: idle, the slowest scenario takes ~2-3 s. Measured next to a Go -race run on a box already
    // oversubscribed by parallel worktrees (load average ~70 on 12 cores) the worst test reached ~15 s. 30 s keeps
    // 2x headroom over that and still fails a hung test quickly. findBy/waitFor get their own 5 s limit
    // (src/test/setup.ts), which stays below this one so a missing element reports "Unable to find…" instead of a
    // bare test timeout.
    testTimeout: 30_000,
  },
});
