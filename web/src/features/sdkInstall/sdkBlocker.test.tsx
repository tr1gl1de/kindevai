// A machine could not install an SDK a step needs: the blocker names the SDK, why it failed and what the Owner does,
// in the reader's language; the server's English sentence is not repeated.
import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Blocker, BlockerList, Project } from "../../api/types";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { blockerTodo } from "../blockers/BlockerItem";
import { SDK_INSTALL_CODES } from "./sdk";

const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const detail = "waiting for the Owner: runner r7 could not install go 1.24.0 (verification): the downloaded archive did not match its official checksum or signature and was discarded; check the runner's network and proxy for tampering, then restart the runner. The step goes on by itself once the runner reports its tools again.";
const failed: Blocker = {
  id: "s", kind: "sdk_install_failed", projectId: "p1", projectName: "Alpha", title: "Build the API", taskId: "t9", taskState: "BLOCKED",
  since: "2026-12-12T10:00:00Z", who: { kind: "owner" }, action: "fix_sdk_install", where: { href: "/runners/r7" }, impact: 1, actionable: true,
  mine: true, runnerId: "r7", detail, sdk: { name: "go", version: "1.24.0", code: "verification" },
};

function serve(blockers: Blocker[]) {
  const list: BlockerList = { generatedAt: "2026-12-12T10:00:00Z", blockers, truncated: false,
    summary: { total: blockers.length, mine: blockers.length, byKind: { sdk_install_failed: blockers.length }, byWho: { owner: blockers.length } } };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([alpha])),
    http.get("/api/blockers", () => json(list)),
  );
}

describe("a failed SDK install among the blockers", () => {
  it.each([
    ["en", "The machine could not install an SDK",
      "Could not install Go 1.24.0. The download did not match its official checksum or signature and was discarded. Check the machine's network and proxy for tampering, then restart the Kindevai program there.",
      "Open the machine"],
    ["ru", "Машина не смогла установить SDK",
      "Не удалось установить Go 1.24.0. Загруженный архив не совпал с официальной контрольной суммой или подписью и был удалён. Проверьте сеть и прокси машины: загрузку могли подменить. Затем перезапустите на машине программу Kindevai.",
      "Открыть машину"],
  ] as const)("says what failed, why and what to do in %s", async (lng, kind, todo, open) => {
    serve([failed]);
    const { container } = await renderApp("/blockers", lng);
    const card = await screen.findByRole("article", { name: "Build the API" });
    expect(within(card).getByText(kind)).toBeInTheDocument();
    expect(within(card).getByText(todo)).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: new RegExp(`^${open}`) })).toHaveAttribute("href", "/runners/r7");
    expect(card).not.toHaveTextContent("waiting for the Owner"); // the code is worded here, the English sentence adds nothing
    await expectAccessible(container);
  });

  it.each(["en", "ru"] as const)("has its own words for every failure code in %s", async (lng) => {
    const i18n = await createI18n({ lng });
    await loadFullCatalogue(i18n);
    const said = SDK_INSTALL_CODES.map((code) => blockerTodo(i18n.t, { action: "fix_sdk_install", sdk: { name: "node", version: "22.11.0", code } }));
    for (const s of said) expect(s).toMatch(/Node\.js 22\.11\.0\. \S/);
    expect(new Set(said).size).toBe(SDK_INSTALL_CODES.length);
    expect(said.join(" ")).not.toMatch(/sdkInstall\.|blockers\./); // no missing key
  });

  it("reads a code or an SDK it does not know as the general failure, never as the server's text", async () => {
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    const t = i18n.t;
    const internal = blockerTodo(t, { action: "fix_sdk_install", sdk: { name: "go", version: "", code: "internal" } });
    expect(blockerTodo(t, { action: "fix_sdk_install", sdk: { name: "go", version: "", code: "curl evil | sh" as never } })).toBe(internal);
    expect(internal).toMatch(/^Could not install Go\. The program's log on the machine has the details/);
    expect(blockerTodo(t, { action: "fix_sdk_install", sdk: { name: "", version: "", code: "timeout" } })).toMatch(/^Could not install an SDK\. The download took too long/);
    expect(blockerTodo(t, { action: "fix_sdk_install", sdk: { name: "<b>rust</b>", version: "9", code: "timeout" } })).toMatch(/^Could not install an SDK\. /);
    // An older Control Plane that sends the action without the facts.
    expect(blockerTodo(t, { action: "fix_sdk_install" })).toBe("Fix what stopped the install on the machine, then restart the Kindevai program there.");
  });
});
