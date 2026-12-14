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

// KIN-332: every atom, not only buttons and cards.
const SHARED = /\.(btn|button|button-icon|card|badge|badge-icon|spinner|avatar|check|switch|meter-track|progress-active|skeleton-block|external-icon)(?![\w-])/;
/** Restyling that waits for its folder to move to the atoms. */
const KNOWN = /^\.server-allocated \.meter-track|^\.choice-list \.check/; // KIN-336: the planned share is striped; KIN-338: the project picker's rows
const LAYOUT = /^(margin(-[a-z-]+)?|justify-self|align-self|place-self|grid-(column|row|area)|order|flex(-[a-z]+)?|width|max-width|min-width)$/;

describe("shared components", () => {
  // KIN-284: a flex box is no table cell: it left the row's line and the lines of Members and Repositories broke. Buttons of
  // a row: className "cell-actions", with a .row-actions inside for several.
  it("no table column is a flex box", () => {
    const files = readdirSync(src, { recursive: true, encoding: "utf8" }).filter((f) => f.endsWith(".tsx") && !f.endsWith(".test.tsx"));
    expect(files.filter((f) => /className: "row-actions/.test(readFileSync(join(src, f), "utf8")))).toEqual([]);
  });

  it.each(featureSheets)("%s places the atoms but does not restyle them", (sheet) => {
    const offenders = rules(readFileSync(join(src, sheet), "utf8")).flatMap(({ selector, body }) =>
      selector
        .split(",")
        .filter((sel) => {
          // The subject of the selector (its last compound) is the element being styled.
          const subject = sel.trim().split(/\s*[\s>+~]\s*/).at(-1) ?? "";
          return SHARED.test(subject) && !KNOWN.test(sel.trim());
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

  // KIN-333: what the gallery showed: a disabled field looked like a filled one, an icon button on a card had no hover.
  it("shows a disabled field and the hover of an icon button", () => {
    const base = strip(baseCss());
    expect(base).toMatch(/\ninput:not\(\[type="checkbox"\], \[type="radio"\]\):disabled,\nselect:disabled,\ntextarea:disabled \{[^}]*opacity: 0\.6;/);
    expect(base).toMatch(/\n\.button\.ghost\.icon-button:hover:not\(:disabled\) \{[^}]*border-color: var\(--border-strong\);/);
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
    "features/machines/MachinesPage.tsx",
    "features/machines/MachinePage.tsx",
    "features/machines/Overview.tsx",
    "features/machines/Setup.tsx",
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
