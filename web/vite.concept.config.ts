import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

/** Puts the script and the styles into the page: one file that opens by a double click, without a server. */
const onePage: Plugin = {
  name: "concept-one-page",
  enforce: "post",
  generateBundle(_, bundle) {
    const page = bundle["concept.html"];
    if (page?.type !== "asset") return;
    let html = String(page.source);
    for (const [name, file] of Object.entries(bundle)) {
      // A function: "$" in the code is not a pattern. A closing tag inside a string would end the page's own.
      if (file.type === "chunk") html = html.replace(/<script type="module"[^>]*><\/script>/, "").replace("</body>", () => `<script type="module">${file.code.replaceAll("</script", "<\\/script")}</script></body>`);
      else if (name.endsWith(".css")) html = html.replace(/<link rel="stylesheet"[^>]*>/, () => `<style>${String(file.source)}</style>`);
      else continue;
      delete bundle[name];
    }
    page.source = html;
  },
};

// KIN-373: the concept as one self-contained file (make concept-page). Never part of the app's build or of the binary.
export default defineConfig({
  base: "./",
  publicDir: false,
  plugins: [react(), onePage],
  build: {
    outDir: "build/concept",
    emptyOutDir: true,
    assetsInlineLimit: Number.MAX_SAFE_INTEGER,
    cssCodeSplit: false,
    chunkSizeWarningLimit: 5_000,
    rolldownOptions: { input: "concept.html", output: { codeSplitting: false } },
  },
});
