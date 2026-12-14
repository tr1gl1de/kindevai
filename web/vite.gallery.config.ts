import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// KIN-333: the gallery as static files for the visual suite (make visual-build), which serves them under /gallery/ with the
// app's own CSP. Never part of the app's build (vite.config.ts) or of the binary. To look at it: make gallery.
export default defineConfig({
  base: "/gallery/",
  plugins: [react()],
  build: {
    outDir: "build/gallery",
    emptyOutDir: true,
    assetsInlineLimit: 0, // the CSP blocks data: fonts
    chunkSizeWarningLimit: 2_000, // both catalogues at once, on purpose
    rolldownOptions: { input: "gallery.html" },
  },
});
