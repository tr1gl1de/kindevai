// KIN-432: what ships in the app is under a licence that lets a public repo redistribute it. New UI primitives are MIT
// (Radix, shadcn/ui pattern); React Bits (MIT + Commons Clause) is never installed (frontend.md).
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

interface Locked {
  version?: string;
  license?: string;
  dev?: boolean;
  dependencies?: Record<string, string>;
}
const lock = JSON.parse(readFileSync("package-lock.json", "utf8")) as { packages: Record<string, Locked> };
const installed = Object.entries(lock.packages).filter(([path]) => path.startsWith("node_modules/"));
const nameOf = (path: string) => path.slice(path.lastIndexOf("node_modules/") + "node_modules/".length);

/** Licences of the shipped (non-dev) tree, with what each covers today. */
const SHIPPED: Record<string, (name: string) => boolean> = {
  MIT: () => true,
  ISC: () => true, // lucide, @ungap/structured-clone
  "0BSD": () => true, // tslib
  "OFL-1.1": (name) => name.startsWith("@fontsource"), // the fonts (KB KIN-A-35)
  "BSD-3-Clause": (name) => name === "highlight.js", // KIN-483: syntax grammars of code blocks; notice in third-party-licenses.txt
  "Apache-2.0": (name) => name === "typescript" || name.startsWith("@typescript/"), // a peer of a build tool, not bundled
};

describe("licences", () => {
  it("ships only packages under an allowed licence", () => {
    const refused = installed
      .filter(([, p]) => !p.dev)
      .filter(([path, p]) => !SHIPPED[p.license ?? ""]?.(nameOf(path)))
      .map(([path, p]) => `${nameOf(path)}: ${p.license ?? "none"}`);
    expect(refused).toEqual([]);
  });

  it("takes the Radix primitives and everything they pull in under MIT (tslib: 0BSD, public-domain-like)", () => {
    const seen = new Set<string>();
    const walk = (name: string) => {
      if (seen.has(name)) return;
      seen.add(name);
      for (const dep of Object.keys(lock.packages[`node_modules/${name}`]?.dependencies ?? {})) walk(dep);
    };
    installed.map(([path]) => nameOf(path)).filter((n) => n.startsWith("@radix-ui/")).forEach(walk);
    expect(seen.size).toBeGreaterThan(0);
    const notMit = [...seen].filter((n) => !["MIT", "0BSD"].includes(lock.packages[`node_modules/${n}`]?.license ?? ""));
    expect(notMit).toEqual([]);
  });

  // KIN-672: the OFL asks that its text and the copyright travel with the fonts, which ship in the binary.
  it("ships the notice and the licence of every font", () => {
    const { dependencies } = JSON.parse(readFileSync("package.json", "utf8")) as { dependencies: Record<string, string> };
    const fonts = Object.keys(dependencies).filter((n) => n.startsWith("@fontsource"));
    expect(fonts).toHaveLength(3);
    const notices = readFileSync("public/third-party-licenses.txt", "utf8");
    for (const f of fonts) {
      expect(notices).toContain(`${f} ${lock.packages[`node_modules/${f}`]!.version}\n`);
      expect(notices).toContain(readFileSync(`node_modules/${f}/LICENSE`, "utf8").trim());
    }
    expect(notices).toContain("Reserved Font Name 'Source'"); // in the font's own name table, not in the package's LICENSE
  });

  it("never installs React Bits", () => {
    expect(installed.map(([path]) => nameOf(path)).filter((n) => /react-?bits/i.test(n))).toEqual([]);
  });
});
