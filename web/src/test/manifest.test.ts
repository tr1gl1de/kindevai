// @vitest-environment node
// KIN-578: "Add to Home Screen" on iPhone and Android: the manifest, its icons (from docs/brand) and the theme colour.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { baseCss } from "./baseCss";

const web = fileURLToPath(new URL("../../", import.meta.url));
const read = (f: string) => readFileSync(`${web}${f}`, "utf8");
const html = read("index.html");
const manifest = JSON.parse(read("public/manifest.webmanifest")) as Record<string, unknown> & {
  icons: { src: string; sizes: string; type: string; purpose: string }[];
};

/** Width, height and whether the PNG has no transparency (colour type 2). */
function png(path: string) {
  const b = readFileSync(`${web}public${path}`);
  return { size: `${b.readUInt32BE(16)}x${b.readUInt32BE(20)}`, opaque: b[25] === 2 };
}

const css = baseCss().replace(/\/\*[\s\S]*?\*\//g, "");
const surface = (selector: string) => {
  const body = css.slice(css.indexOf("{", css.indexOf(`${selector} {`)) + 1);
  return /--surface:\s*(?:var\([^,]+,\s*)?(#[0-9a-f]{6})/i.exec(body)![1]!.toLowerCase();
};

describe("web app manifest", () => {
  it("opens the whole app on its own, from its root", () => {
    expect(manifest).toMatchObject({ name: "Kindevai", short_name: "Kindevai", id: "/", start_url: "/", scope: "/", display: "standalone" });
    expect(manifest.background_color).toBe("#f9f6ec");
    expect(manifest.theme_color).toBe(surface(":root"));
  });

  it("has 192 and 512 icons and a maskable one with no transparent corners", () => {
    expect(manifest.icons.map((i) => [i.sizes, i.purpose])).toEqual([["192x192", "any"], ["512x512", "any"], ["512x512", "maskable"]]);
    for (const icon of manifest.icons) {
      expect(icon.type).toBe("image/png");
      expect(png(icon.src).size).toBe(icon.sizes);
    }
    expect(manifest.icons.filter((i) => i.purpose === "maskable").map((i) => png(i.src).opaque)).toEqual([true]);
  });

  it("is linked from the page, with the name iPhone takes instead of the tab's title", () => {
    expect(html).toContain('<link rel="manifest" href="/manifest.webmanifest" />');
    expect(html).toContain('<meta name="apple-mobile-web-app-title" content="Kindevai" />');
    expect(png("/apple-touch-icon.png").opaque).toBe(true);
  });

  it("colours the browser's bar like the app's header in both themes", () => {
    for (const [scheme, selector] of [["light", ":root"], ["dark", ':root[data-theme="dark"]']] as const) {
      expect(html).toContain(`<meta name="theme-color" content="${surface(selector)}" media="(prefers-color-scheme: ${scheme})" />`);
    }
  });
});
