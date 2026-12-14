// @vitest-environment node
// KIN-331: the interface is built bottom-up. A lower layer never imports a higher one, nothing in ui/ knows a feature,
// and controls written by hand in features only become fewer.
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, posix } from "node:path";
import { fileURLToPath } from "node:url";
import { HELPERS, LAYERS, RAW_ALLOWED } from "./layers";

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

describe("controls written by hand", () => {
  const kinds = [
    /<button[\s>]/g,
    /type=\{?["'`](?:checkbox|radio)["'`]/g,
    /<select[\s>]/g,
    /<progress[\s>]/g,
    /className=\{?["`](?:[\w-]+ )*spinner[ "`]/g,
    /className=\{?["`](?:[\w-]+ )*badge[ "`]/g,
  ];
  const folder = (f: string) => /^(features\/[^/]+|(?!ui\/|gallery\/)[^/]+)\//.exec(f)?.[1];
  const counts = new Map<string, number[]>();
  for (const f of sources) {
    const at = folder(f);
    if (!at || !f.endsWith(".tsx")) continue;
    const code = read(f);
    const sum = counts.get(at) ?? kinds.map(() => 0);
    counts.set(at, sum.map((n, i) => n + (code.match(kinds[i]!) ?? []).length));
  }
  const names = ["<button>", "checkbox/radio", "<select>", "<progress>", "spinner", "badge"];

  it.each([...counts])("%s has no more of them than before: use the atoms of web/src/ui", (at, found) => {
    const allowed = RAW_ALLOWED[at] ?? kinds.map(() => 0);
    expect(found.flatMap((n, i) => (n > allowed[i]! ? [`${names[i]}: ${n}, allowed ${allowed[i]}`] : []))).toEqual([]);
  });

  it("lists only folders that still have some", () => {
    expect(Object.keys(RAW_ALLOWED).filter((at) => !counts.get(at)?.some((n) => n > 0))).toEqual([]);
  });
});
