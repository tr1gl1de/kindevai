// @vitest-environment node
// KIN-331: the interface is built bottom-up. A lower layer never imports a higher one, nothing in ui/ knows a feature,
// and no screen writes a control by hand.
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, posix } from "node:path";
import { fileURLToPath } from "node:url";
import { HELPERS, LAYERS } from "./layers";

const src = fileURLToPath(new URL("../", import.meta.url));
const read = (f: string) => readFileSync(join(src, f), "utf8");
const sources = readdirSync(src, { recursive: true, encoding: "utf8" })
  .map((f) => f.replaceAll("\\", "/"))
  .filter((f) => /\.tsx?$/.test(f) && !/\.(test|d)\.tsx?$/.test(f) && !f.startsWith("test/"));

/** The modules a file names, as paths under src without the extension; packages are left out. */
function imports(file: string): string[] {
  return [...read(file).matchAll(/(?:\bfrom\s*|\bimport\s*\(?\s*)["'](\.[^"'?]+)/g)]
    .map((m) => posix.normalize(posix.join(dirname(file), m[1]!)).replace(/\.[jt]sx?$/, ""))
    .filter((m) => !m.endsWith(".css"));
}

const order = ["atom", "molecule", "organism"] as const;
const layerOf = new Map<string, number>(order.flatMap((layer, i) => LAYERS[layer].map((m) => [`ui/${m}`, i] as const)));
const listed = [...order.flatMap((l) => [...LAYERS[l]]), ...HELPERS].map((m) => `ui/${m}`);

describe("layers of the interface", () => {
  it("puts every module of ui/ into one layer, or among the helpers", () => {
    const modules = sources.filter((f) => f.startsWith("ui/")).map((f) => f.replace(/\.tsx?$/, ""));
    expect([...listed].sort()).toEqual(modules.sort());
  });

  it("imports only modules of ui/ that have a layer, so none slips past the next rule", () => {
    const known = new Set<string>(listed);
    const offenders = sources.flatMap((f) => imports(f).filter((m) => /^ui(\/|$)/.test(m) && !known.has(m)).map((m) => `${f} -> ${m}`));
    expect(offenders).toEqual([]);
  });

  it("never imports a higher layer from a lower one", () => {
    const offenders = sources
      .filter((f) => f.startsWith("ui/"))
      .flatMap((f) => {
        const own = layerOf.get(f.replace(/\.tsx?$/, "")) ?? -1; // a helper draws nothing, so it needs no component
        return imports(f).filter((m) => (layerOf.get(m) ?? -1) > own).map((m) => `${f} -> ${m}`);
      });
    expect(offenders).toEqual([]);
  });

  it("keeps ui/ free of features and of the shell", () => {
    const offenders = sources
      .filter((f) => f.startsWith("ui/"))
      .flatMap((f) => imports(f).filter((m) => /^(features|app|gallery)(\/|$)/.test(m)).map((m) => `${f} -> ${m}`));
    expect(offenders).toEqual([]);
  });
});

// KIN-333: the gallery is for development. The app's build starts at index.html alone, so what nothing of the app imports
// cannot ship.
describe("gallery", () => {
  it("is out of the app's reach", () => {
    expect(sources.filter((f) => !f.startsWith("gallery/")).flatMap((f) => imports(f).filter((m) => m.startsWith("gallery")).map((m) => `${f} -> ${m}`))).toEqual([]);
    expect(readFileSync(join(src, "../index.html"), "utf8")).not.toContain("gallery");
    expect(readFileSync(join(src, "../vite.config.ts"), "utf8")).not.toContain("gallery");
  });
});

// KIN-373: the concept of the next shell is for development too. Delete this with src/concept once the owner has chosen.
describe("concept", () => {
  it("is out of the app's reach", () => {
    expect(sources.filter((f) => !f.startsWith("concept/")).flatMap((f) => imports(f).filter((m) => m.startsWith("concept")).map((m) => `${f} -> ${m}`))).toEqual([]);
    expect(readFileSync(join(src, "../index.html"), "utf8")).not.toContain("concept");
    expect(readFileSync(join(src, "../vite.config.ts"), "utf8")).not.toContain("concept");
  });
});

// KIN-338: the last folder is on the atoms, so there is nothing left to count down.
describe("controls written by hand", () => {
  const kinds: [name: string, code: RegExp][] = [
    ["<button>: ui/Button (BareButton draws itself)", /<button(?![\w-])/],
    ["<input>: ui/Input, ui/Field, ui/Choice, ui/FilePicker", /<input(?![\w-])/],
    ["<textarea>: ui/Input, ui/Field", /<textarea(?![\w-])/],
    ["<select>: ui/Input, ui/Field", /<select(?![\w-])/],
    ["<progress>: ui/Progress, ui/Meter", /<progress(?![\w-])/],
    ["<fieldset>: ui/FieldGroup, ui/Segmented, ui/Toolbar", /<fieldset(?![\w-])/],
    ["spinner: ui/Spinner", /className=.*["'`](?:[\w-]+ )*spinner[ "'`]/],
    ["badge: ui/Badge", /className=.*["'`](?:[\w-]+ )*badge[ "'`]/],
    ["link to another site: ui/ExternalLink", /target=\{?\s*["'`]_blank/],
  ];
  const screens = sources.filter((f) => f.endsWith(".tsx") && !/^(ui|gallery)\//.test(f));

  it.each(kinds)("no screen has a %s", (_name, code) => {
    expect(screens.length).toBeGreaterThan(100);
    expect(screens.filter((f) => code.test(read(f)))).toEqual([]);
  });
});
