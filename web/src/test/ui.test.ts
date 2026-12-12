// @vitest-environment node
// KIN-156: buttons and cards come from web/src/ui and styles.css. A feature may place a shared component in its
// layout (margins, alignment, grid placement) but never restyle it, and the migrated surfaces render buttons through
// <Button> instead of hand-written class lists.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { baseCss } from "./baseCss";

const src = fileURLToPath(new URL("../", import.meta.url));
const strip = (s: string) => s.replace(/\/\*[\s\S]*?\*\//g, "");
const featureSheets = readdirSync(join(src, "features"), { withFileTypes: true })
  .filter((d) => d.isDirectory())
  .flatMap((d) =>
    readdirSync(join(src, "features", d.name))
      .filter((f) => f.endsWith(".css"))
      .map((f) => `features/${d.name}/${f}`),
  );

// Every `selector { body }` rule, at any @media depth.
const rules = (css: string) =>
  [...strip(css).matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({ selector: m[1]!.trim(), body: m[2]! }));

const SHARED = /\.(btn|button|card)(?![\w-])/;
const LAYOUT = /^(margin(-[a-z-]+)?|justify-self|align-self|place-self|grid-(column|row|area)|order|flex(-[a-z]+)?|width|max-width|min-width)$/;

describe("shared components", () => {
  it.each(featureSheets)("%s does not restyle .btn, .button or .card", (sheet) => {
    const offenders = rules(readFileSync(join(src, sheet), "utf8")).flatMap(({ selector, body }) =>
      selector
        .split(",")
        .filter((sel) => {
          // The subject of the selector (its last compound) is the element being styled.
          const subject = sel.trim().split(/\s*[\s>+~]\s*/).at(-1) ?? "";
          return SHARED.test(subject);
        })
        .flatMap((sel) =>
          body
            .split(";")
            .filter((d) => d.includes(":"))
            .map((d) => d.slice(0, d.indexOf(":")).trim())
            .filter((prop) => !LAYOUT.test(prop))
            .map((prop) => `${sel.trim()} { ${prop} }`),
        ),
    );
    expect(offenders).toEqual([]);
  });

  it("draws danger buttons as an outline, filled only to confirm in a dialog", () => {
    const base = strip(baseCss());
    expect(base).toMatch(/\n\.button\.danger \{[^}]*background: transparent;[^}]*color: var\(--danger\);/);
    expect(base).toMatch(/\n\.dialog-actions \.button\.danger \{[^}]*background: var\(--danger\);/);
  });

  // KIN-179: by the table's own width (DataTable's cardsBelow sets .table-cards), not the viewport's.
  it("reflows data tables into labelled cards when the table is narrow", () => {
    const base = strip(baseCss());
    const c = ".table-wrap.table-cards ";
    const esc = c.replace(/\./g, "\\.");
    expect(base).toMatch(new RegExp(`${esc}\\.data-table tr,?[^{]*\\{[^}]*display: block`));
    expect(base).toMatch(new RegExp(`${esc}\\.cell-value \\{[^}]*overflow-wrap: anywhere;`));
    // The label is drawn for sighted users only: screen readers already hear the column header (KIN-163).
    expect(base).toMatch(new RegExp(`${esc}\\.data-table td\\[data-label\\]::before \\{[^}]*content: attr\\(data-label\\) / "";`));
    // Clipped, not display: none — screen readers keep the column headers; DataTable renders them without sort
    // buttons there, and a "Sort by" select sorts instead (KIN-163).
    expect(base).not.toMatch(/\.data-table thead \{[^}]*display: none/);
    expect(base).toMatch(new RegExp(`${esc}\\.data-table thead \\{[^}]*clip-path: inset\\(50%\\);`));
    expect(base).toMatch(/\n\.table-sort \{[^}]*display: none;/);
    expect(base).toMatch(new RegExp(`${esc}\\.table-sort \\{[^}]*display: flex;`));
  });

  // KIN-270: one icon module; brand art and charts draw their own.
  it("draws every icon with ui/Icon", () => {
    const own = new Set(["ui/Icon.tsx", "ui/BrandLogo.tsx", "ui/Kibi.tsx", "ui/chart/ChartFrame.tsx"]);
    const offenders = (readdirSync(src, { recursive: true }) as string[])
      .map((f) => f.replaceAll("\\", "/"))
      .filter((f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx") && !own.has(f))
      .filter((f) => /<svg[\s>]/.test(readFileSync(join(src, f), "utf8")));
    expect(offenders).toEqual([]);
  });

  it("defines no .btn class anywhere", () => {
    const all = [baseCss(), ...featureSheets.map((f) => readFileSync(join(src, f), "utf8"))];
    expect(all.filter((css) => /\.btn(?![\w-])/.test(strip(css)))).toEqual([]);
  });

  it.each([
    "features/dashboard/OverviewPage.tsx",
    "features/dashboard/IntegrationsCard.tsx",
    "features/dashboard/KpiRow.tsx",
    "features/tasks/TasksPage.tsx",
    "features/runners/RunnersPage.tsx",
    "features/runners/RunnerPage.tsx",
    "features/approvals/ApprovalsPage.tsx",
    "features/alerts/AlertsPage.tsx",
    "features/identity/UsersPage.tsx",
    "features/projects/ProjectPage.tsx",
    "features/integrations/ProjectIntegrationsPanel.tsx",
    "features/audit/AuditPage.tsx",
  ])("%s renders buttons with <Button> and tables with <DataTable>", (file) => {
    const code = readFileSync(join(src, file), "utf8");
    expect(code).not.toMatch(/<button[\s>]/);
    expect(code).not.toMatch(/className="button[ "]/);
    expect(code).not.toMatch(/<table[\s>]/);
  });
});
