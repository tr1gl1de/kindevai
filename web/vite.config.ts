import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import { bundleBudget } from "./tooling/bundleBudget.ts";

// The build lands in dist/app, which the Go package `web` embeds into the Control Plane binary.
export default defineConfig({
  plugins: [
    react(),
    // KIN-161: the JS of a first visit (shell, sign-in, Overview, English catalogue), uncompressed. Measured 538 kB with
    // the KIN-158 dashboard (was one 882 kB chunk); React 19 + router + query + i18next alone are ~320 kB, so the
    // issue's 300 kB target needs a lighter framework (KIN-174). Raise only with a reason in the PR.
    // KIN-159: 570 kB — the task page's EN strings (header, timeline, statuses; ~5 kB) live in the eager catalogue.
    bundleBudget({ limit: 570_000, startup: ["src/features/dashboard/OverviewPage.tsx", "src/i18n/locales/en.ts"] }),
  ],
  build: {
    outDir: "dist/app",
    emptyOutDir: true,
    // The CSP (default-src 'self') blocks data: fonts: tiny font subsets ship as files like the rest (KIN-161).
    assetsInlineLimit: (file) => (file.endsWith(".woff2") ? false : undefined),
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
