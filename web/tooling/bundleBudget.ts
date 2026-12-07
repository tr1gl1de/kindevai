import type { Plugin } from "vite";

/** The part of a Rollup/Rolldown output chunk the budget reads. */
export interface ChunkLike {
  type: "chunk";
  fileName: string;
  code: string;
  isEntry: boolean;
  imports: string[];
  facadeModuleId: string | null;
}

type Bundle = Record<string, ChunkLike | { type: "asset" }>;

const isChunk = (x: Bundle[string] | undefined): x is ChunkLike => x?.type === "chunk";

/**
 * The JavaScript a first visit downloads: the entry chunks with everything they import statically, plus the chunks of
 * the start-up modules (lazy ones that load right away, such as the first page and the language catalogue) with their
 * static imports. Sizes are uncompressed bytes.
 */
export function initialJs(bundle: Bundle, startup: string[]) {
  const chunks = Object.values(bundle).filter(isChunk);
  const seen = new Set<string>();
  const visit = (c: ChunkLike) => {
    if (seen.has(c.fileName)) return;
    seen.add(c.fileName);
    for (const name of c.imports) {
      const dep = bundle[name];
      if (isChunk(dep)) visit(dep);
    }
  };
  chunks.filter((c) => c.isEntry).forEach(visit);
  for (const mod of startup) {
    const c = chunks.find((x) => x.facadeModuleId?.endsWith(`/${mod}`));
    if (!c) throw new Error(`bundle budget: no chunk for start-up module ${mod}; is it still imported lazily?`);
    visit(c);
  }
  const files = [...seen];
  const encoder = new TextEncoder();
  const bytes = files.reduce((sum, f) => sum + encoder.encode((bundle[f] as ChunkLike).code).length, 0);
  return { files, bytes };
}

const kb = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(1)} kB` : `${n} B`); // kB as Vite reports them

/**
 * KIN-161: fails `vite build` (and so `make build`) when the first visit's JavaScript passes the limit, so the route
 * code splitting cannot silently erode.
 */
export function bundleBudget({ limit, startup }: { limit: number; startup: string[] }): Plugin {
  return {
    name: "kindevai-bundle-budget",
    apply: "build",
    generateBundle(_options, bundle) {
      const { files, bytes } = initialJs(bundle as unknown as Bundle, startup);
      const report = `initial JS ${kb(bytes)} (${bytes} B) in ${files.length} chunks, budget ${kb(limit)} (${limit} B)`;
      if (bytes > limit) this.error(`bundle budget exceeded: ${report}. Load the new code lazily or raise the budget with a reason.`);
      this.info?.(report);
    },
  };
}
