import { readFile } from "node:fs/promises";
import { transformWithOxc, type Plugin } from "vite";

type Tree = { [key: string]: string | Tree };

/**
 * Splits a catalogue into the keys under a core prefix (a prefix of the full dotted key, such as `app.` or
 * `tasks.state_`) and the rest. Deep-merging the halves gives the catalogue back.
 */
export function splitCatalogue(messages: Tree, corePrefixes: readonly string[]) {
  const used = new Set<string>();
  const walk = (node: Tree, path: string): { core?: Tree; rest?: Tree } => {
    const out: { core?: Tree; rest?: Tree } = {};
    for (const [k, v] of Object.entries(node)) {
      const key = `${path}${k}`;
      if (typeof v === "string") {
        const hit = corePrefixes.find((p) => key.startsWith(p));
        if (hit) used.add(hit);
        const side = hit ? "core" : "rest";
        (out[side] ??= {})[k] = v;
        continue;
      }
      const sub = walk(v, `${key}.`);
      if (sub.core) (out.core ??= {})[k] = sub.core;
      if (sub.rest) (out.rest ??= {})[k] = sub.rest;
    }
    return out;
  };
  const { core = {}, rest = {} } = walk(messages, "");
  const unused = corePrefixes.filter((p) => !used.has(p));
  if (unused.length) throw new Error(`catalogue split: core prefixes match no key: ${unused.join(", ")}`);
  return { core, rest };
}

/**
 * The catalogue keys (or, for a template literal, the static start of the key) that a module's code names and the
 * core catalogue does not cover.
 */
export function uncoveredKeys(code: string, namespaces: readonly string[], corePrefixes: readonly string[]) {
  const ns = namespaces.map((n) => n.replace(/[^\w]/g, "")).join("|");
  const refs = [...code.matchAll(new RegExp(`["'\`]((?:${ns})\\.[\\w.]*)`, "g"))].map((m) => m[1] as string);
  return [...new Set(refs)].filter((ref) => !corePrefixes.some((p) => ref.startsWith(p)));
}

/** Ways to name a key that the guard cannot read: namespaces and key prefixes. */
export const usesUncheckedKeys = (code: string) => /\bkeyPrefix\b|useTranslation\(\s*["'`[]|\bns\s*:/.test(code);

/**
 * A half of a catalogue as a module. An object literal (KIN-598): the earlier `JSON.parse` of a string escaped every
 * quote, which cost the first visit bytes.
 */
export const catalogueModule = (half: Tree) => `export default ${JSON.stringify(half)};`;

const PART = /\/src\/i18n\/locales\/(\w+)\.ts\?(core|rest)$/;

/** Evaluates a catalogue module (plain TypeScript data, type-only imports) and returns its exported object. */
async function evaluate(file: string): Promise<Tree> {
  const { code } = await transformWithOxc(await readFile(file, "utf8"), file);
  const mod = (await import(`data:text/javascript;base64,${Buffer.from(code).toString("base64")}`)) as Record<string, unknown>;
  const value = Object.values(mod).find((v) => typeof v === "object" && v !== null);
  if (!value) throw new Error(`catalogue split: ${file} exports no catalogue object`);
  return value as Tree;
}

/**
 * KIN-174: `src/i18n/locales/<lng>.ts?core` and `?rest` are the two halves of a catalogue (the source files stay whole).
 * At build time it also fails when code the first visit runs without the full catalogue (everything reachable from the
 * entry, except the pages `gatedBy` loads after the rest) names a key outside core.
 */
export function catalogueSplit({ core, gatedBy, ungated }: { core: readonly string[]; gatedBy: string[]; ungated: string[] }): Plugin {
  return {
    name: "kindevai-catalogue-split",
    enforce: "pre",
    async load(id) {
      const m = PART.exec(id);
      if (!m) return null;
      const file = id.slice(0, id.indexOf("?"));
      this.addWatchFile(file);
      const half = splitCatalogue(await evaluate(file), core)[m[2] as "core" | "rest"];
      return catalogueModule(half);
    },
    async generateBundle() {
      const ids = [...this.getModuleIds()];
      const en = ids.find((id) => /\/src\/i18n\/locales\/en\.ts\?core$/.test(id));
      if (!en) return;
      const namespaces = Object.keys(await evaluate(en.slice(0, en.indexOf("?"))));
      const seen = new Set<string>();
      const queue = ids.filter((id) => this.getModuleInfo(id)?.isEntry);
      const problems: string[] = [];
      while (queue.length) {
        const id = queue.pop() as string;
        if (seen.has(id)) continue;
        seen.add(id);
        const info = this.getModuleInfo(id);
        if (!info) continue;
        const own = id.includes("/src/") && !id.includes("/node_modules/") && !id.includes("/src/i18n/locales/");
        const missing: string[] = own && info.code ? uncoveredKeys(info.code, namespaces, core) : [];
        if (own && info.code && usesUncheckedKeys(info.code)) missing.push("(keyPrefix / namespace: name full keys instead)");
        if (missing.length) problems.push(`${id.replace(/^.*\/src\//, "src/")}: ${missing.join(", ")}`);
        queue.push(...info.importedIds);
        const gated = gatedBy.some((g) => id.endsWith(`/${g}`));
        queue.push(...info.dynamicallyImportedIds.filter((d) => !gated || ungated.some((u) => d.endsWith(`/${u}`))));
      }
      if (problems.length) {
        this.error(
          `catalogue split: code of the first visit uses keys outside the core catalogue (src/i18n/core.ts):\n  ${problems.join("\n  ")}\n` +
            "Add their prefixes to the core list, or load that code as a page.",
        );
      }
    },
  };
}
