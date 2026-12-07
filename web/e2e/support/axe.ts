import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import type { Page } from "@playwright/test";

// axe-core (already a devDependency) is evaluated in the page, not added as a <script>: the app's CSP forbids
// inline scripts, and the suite must not bypass the CSP (it checks that nothing on the page violates it).
const source = readFileSync(createRequire(import.meta.url).resolve("axe-core/axe.min.js"), "utf8");

import type { Variant } from "./matrix";

export interface Violation {
  id: string;
  impact: string | null;
  help: string;
  targets: string[];
}

/** WCAG 2.2 A/AA violations of the current page (axe rules with those tags, layout-based ones included). */
export async function axeViolations(page: Page): Promise<Violation[]> {
  await page.evaluate(source);
  return page.evaluate(async () => {
    const axe = (window as unknown as { axe: { run: (ctx: Document, opts: object) => Promise<AxeResult> } }).axe;
    interface AxeResult {
      violations: { id: string; impact: string | null; help: string; nodes: { target: unknown[] }[] }[];
    }
    const res = await axe.run(document, {
      runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22a", "wcag22aa"] },
      resultTypes: ["violations"],
    });
    return res.violations.map((v) => ({
      id: v.id,
      impact: v.impact,
      help: v.help,
      targets: v.nodes.map((n) => n.target.join(" ")),
    }));
  });
}

/**
 * Violations the suite already knows about, each owned by a follow-up issue that removes its entry when fixed. An
 * entry hides only the matching nodes; anything else on the page still fails. Keep this list short and specific.
 */
interface KnownIssue {
  rule: string;
  issue: string;
  why: string;
  screens?: string[];
  miniApp?: boolean;
  target?: RegExp;
}

export const knownIssues: KnownIssue[] = [
  {
    rule: "color-contrast",
    miniApp: true,
    issue: "KIN-164",
    why: "Telegram's default palette as --primary/--link (#3390ec, #8774e1) is under 4.5:1 with white text and on its own background",
  },
  {
    rule: "label-content-name-mismatch",
    target: /^li\[data-key="p:/,
    issue: "KIN-164",
    why: "an expanded project treeitem is named by its row only, axe counts the child tasks' text as its content",
  },
  {
    rule: "label-content-name-mismatch",
    screens: ["alerts"],
    target: /td\[data-label=/,
    issue: "KIN-164",
    why: "alert row actions: the accessible name does not contain the visible label",
  },
  {
    rule: "scrollable-region-focusable",
    screens: ["task-chat"],
    target: /\.table-wrap/,
    issue: "KIN-164",
    why: "the task page's table wrapper scrolls on phones but cannot take keyboard focus",
  },
];

/** The violations left after removing the known issues of this screen and variant. */
export function unknownViolations(violations: Violation[], screen: string, variant: Variant): Violation[] {
  const known = (rule: string, target: string) =>
    knownIssues.some(
      (k) =>
        k.rule === rule &&
        (k.screens === undefined || k.screens.includes(screen)) &&
        (k.miniApp === undefined || k.miniApp === variant.miniApp) &&
        (k.target === undefined || k.target.test(target)),
    );
  return violations
    .map((v) => ({ ...v, targets: v.targets.filter((t) => !known(v.id, t)) }))
    .filter((v) => v.targets.length > 0);
}
