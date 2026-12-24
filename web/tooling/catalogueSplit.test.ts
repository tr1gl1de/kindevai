// KIN-174: the first visit loads only the strings of the shell, sign-in and Overview; the rest arrives with any other page.
import { describe, expect, it } from "vitest";
import { catalogueModule, splitCatalogue, uncoveredKeys, usesUncheckedKeys } from "./catalogueSplit";

const messages = {
  app: { title: "Kindevai", loading: "Loading…" },
  tasks: { title: "Tasks", state_queued: "Queued", state_done: "Done" },
  audit: { title: "Audit", kinds: { a: "A" } },
};

describe("splitCatalogue", () => {
  it("puts every key under a core prefix in core and the others in rest, so together they are the whole catalogue", () => {
    const { core, rest } = splitCatalogue(messages, ["app.", "tasks.state_"]);
    expect(core).toEqual({ app: messages.app, tasks: { state_queued: "Queued", state_done: "Done" } });
    expect(rest).toEqual({ tasks: { title: "Tasks" }, audit: messages.audit });
  });

  it("refuses a core prefix that matches no key, so the list cannot rot", () => {
    expect(() => splitCatalogue(messages, ["app.", "gone."])).toThrow(/gone\./);
  });
});

describe("catalogueModule", () => {
  it("is the half as an object literal: a JSON string would escape every quote and cost the first visit bytes (KIN-598)", async () => {
    const tree = { app: { title: 'A "quoted" name', line: "one\u2028two" } };
    const code = catalogueModule(tree);
    expect(code).not.toContain("JSON.parse");
    const mod = (await import(/* @vite-ignore */ `data:text/javascript;base64,${Buffer.from(code).toString("base64")}`)) as { default: unknown };
    expect(mod.default).toEqual(tree);
  });
});

describe("uncoveredKeys", () => {
  const namespaces = Object.keys(messages);
  it("lists the keys and key prefixes a module uses outside core", () => {
    const code = 't("app.title"); t(`tasks.state_${s}`); t("tasks.title"); t(\'audit.kinds.a\'); x("nothing.here")';
    expect(uncoveredKeys(code, namespaces, ["app.", "tasks.state_"])).toEqual(["tasks.title", "audit.kinds.a"]);
  });

  it("treats a dynamic key as covered only when its whole prefix is core", () => {
    expect(uncoveredKeys("t(`tasks.${k}`)", namespaces, ["tasks.state_"])).toEqual(["tasks."]);
    expect(uncoveredKeys("t(`tasks.state_${k}`)", namespaces, ["tasks.state_"])).toEqual([]);
  });
});

describe("usesUncheckedKeys", () => {
  it("flags key prefixes and namespaces, which hide the full key from the guard", () => {
    expect(usesUncheckedKeys('useTranslation("tasks")')).toBe(true);
    expect(usesUncheckedKeys('useTranslation(undefined, { keyPrefix: "tasks" })')).toBe(true);
    expect(usesUncheckedKeys('t("title", { ns: "tasks" })')).toBe(true);
    expect(usesUncheckedKeys('const { t } = useTranslation(); t("tasks.title", { n: 1 })')).toBe(false);
  });
});
