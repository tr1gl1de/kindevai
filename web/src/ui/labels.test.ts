import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import { createI18n, loadFullCatalogue } from "../i18n";
import { agentLabel, approverLabel, authorLabel, cliName } from "./labels";

// KIN-202: actor and CLI codes the Go code writes (agents, approvers, plan authors) never reach the UI raw.
const tFor = async (lng: "en" | "ru") => {
  const i = await createI18n({ lng });
  await loadFullCatalogue(i);
  return i.t as TFunction;
};

// A string path, not new URL(): jsdom replaces the URL global, which fileURLToPath rejects.
const internalDir = join(dirname(fileURLToPath(import.meta.url)), "../../../internal");

/** Values of the Go constants matching re (group 1) in the non-test files under dir (relative to internal/). */
function goConstants(dir: string, re: RegExp): string[] {
  const out = new Set<string>();
  const root = join(internalDir, dir);
  for (const f of readdirSync(root, { recursive: true, encoding: "utf8" })) {
    if (!f.endsWith(".go") || f.endsWith("_test.go")) continue;
    for (const m of readFileSync(join(root, f), "utf8").matchAll(re)) out.add(m[1]!);
  }
  return [...out].sort();
}

describe("actor and CLI labels (KIN-202)", () => {
  // The runner's agent adapters (protocol.Adapter*) and the workflow's own agents (workflow/domain.Agent*).
  const adapters = [
    ...goConstants("protocol", /\bAdapter[A-Z]\w*\s*=\s*"([a-z][a-z0-9_-]*)"/g),
    ...goConstants("workflow/domain", /\bAgent[A-Z]\w*\s*=\s*"([a-z][a-z0-9_-]*)"/g),
  ];
  const approvers = goConstants("approvals/domain", /\bPolicyApprover\s*=\s*"([a-z]+)"/g);

  it("finds the codes in the Go code", () => {
    expect(adapters).toEqual(expect.arrayContaining(["claude", "codex", "mock", "publish"]));
    expect(approvers).toEqual(["policy"]);
  });

  it.each(["en", "ru"] as const)("labels every agent, planner and approver code in %s", async (lng) => {
    const t = await tFor(lng);
    expect(adapters.filter((a) => agentLabel(t, a) === a)).toEqual([]);
    expect(adapters.filter((a) => /planner\//.test(authorLabel(t, `planner/${a}`)))).toEqual([]);
    expect(approvers.filter((a) => approverLabel(t, a) === a)).toEqual([]);
  });

  it("names the CLIs, the planner and the policy in EN and RU", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    expect(cliName("claude")).toBe("Claude Code");
    expect(cliName("codex")).toBe("Codex");
    expect(agentLabel(en, "claude")).toBe("Claude Code");
    expect(agentLabel(ru, "codex")).toBe("Codex");
    expect(agentLabel(en, "publish")).toBe("Built-in publisher");
    expect(agentLabel(ru, "publish")).toBe("Встроенная публикация");
    expect(agentLabel(en, "mock")).toBe("Simulated agent");
    expect(authorLabel(en, "planner/claude")).toBe("AI planner (Claude Code)");
    expect(authorLabel(ru, "planner/codex")).toBe("ИИ-планировщик (Codex)");
    expect(authorLabel(en, "mock-planner")).toBe("Simulated planner");
    expect(authorLabel(en, "alice")).toBe("alice");
    expect(approverLabel(en, "policy")).toBe("the risk policy");
    expect(approverLabel(ru, "policy")).toBe("политика риска");
    expect(approverLabel(ru, "alice")).toBe("alice");
    // A CLI added later keeps its id rather than vanishing.
    expect(agentLabel(en, "gemini")).toBe("gemini");
  });
});
