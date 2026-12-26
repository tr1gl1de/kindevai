// KIN-656: cards of the tracker actions (KIN-649/650) and of a kind of action this page does not know.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { OrchestratorAction } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { ProjectChat } from "./ProjectChat";
import { safeUrl } from "./text";

const old = "2026-12-16T10:00:00Z";
const act = (id: string, over: Partial<OrchestratorAction>): OrchestratorAction =>
  ({ id, cursor: 1, type: "comment_issue", status: "applied", payloadHash: "h", payload: "{}", tasks: [], messageId: "m2", createdAt: old, ...over });
const issue = { key: "DAB-85", title: "<img src=x> Login", url: "https://yt.example.com/issue/DAB-85" };

async function show(actions: OrchestratorAction[], locale: Locale = "en") {
  server.use(
    http.get("/api/projects/p1/orchestrator/messages", () => json({ nextBefore: 0, messages: [{ id: "m2", cursor: 2, role: "assistant", text: "Done.", createdAt: old }] })),
    http.get("/api/projects/p1/orchestrator/actions", () => json({ actions, nextBefore: 0 })),
  );
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  const view = render(
    <QueryClientProvider client={createQueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter><ProjectChat projectId="p1" userId="u1" /></MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  const list = await screen.findByRole("list", { name: locale === "en" ? "Actions of the orchestrator" : "Действия оркестратора" });
  return { ...view, list };
}

describe("tracker action cards", () => {
  it("says a comment was added, with the issue as a safe link and the words as text", async () => {
    const { list, container } = await show([act("a1", { issue, proposal: { text: "<b>ship it</b>" } })]);
    expect(within(list).getByText("Comment added")).toBeInTheDocument();
    expect(within(list).getByRole("link", { name: /DAB-85/ })).toHaveAttribute("href", issue.url);
    expect(within(list).getByText("<b>ship it</b>")).toBeInTheDocument();
    expect(container.querySelector("img, b")).toBeNull();
    await expectAccessible(container);
  });

  // On a touch screen the link is a flex row (`a.tap-link`): loose words lost the space after the key (KIN-686).
  it("keeps the key and the title one run of text inside the link", async () => {
    const { list } = await show([act("a1", { issue })]);
    const link = within(list).getByRole("link", { name: /DAB-85/ });
    expect([...link.childNodes].map((n) => n.nodeName.toLowerCase())).toEqual(["span", "svg"]);
    expect(link).toHaveTextContent("DAB-85 <img src=x> Login");
  });

  it("links nothing for an address that is not http(s)", async () => {
    const { list } = await show([act("a1", { issue: { key: "DAB-85", url: "javascript:alert(1)" }, proposal: { text: "x" } })]);
    expect(within(list).getByText("DAB-85")).toBeInTheDocument();
    expect(within(list).queryByRole("link")).toBeNull();
    for (const bad of ["javascript:alert(1)", "data:text/html,x", "https://u:p@example.com/", "/relative", ""]) expect(safeUrl(bad)).toBeUndefined();
  });

  it("names the new stage, a created issue and a started task", async () => {
    const { list } = await show([
      act("a1", { type: "set_stage", issue, proposal: { stage: "Review" } }),
      act("a2", { cursor: 2, type: "create_issue", issue: { key: "DAB-90", title: "New one" } }),
      act("a3", { cursor: 3, type: "start_task", issue, tasks: [{ id: "t1", title: "Login", state: "RUNNING" }] }),
    ]);
    expect(within(list).getByText("Stage changed")).toBeInTheDocument();
    expect(within(list).getByText("New stage: Review")).toBeInTheDocument();
    expect(within(list).getByText("Created in the tracker")).toBeInTheDocument();
    expect(within(list).getByText("Task started")).toBeInTheDocument();
    expect(within(list).getByRole("link", { name: "Login" })).toHaveAttribute("href", "/tasks/t1");
  });

  it("shows a write that waits for the tracker as queued, and a refusal with its reason", async () => {
    const { list } = await show([
      act("a1", { status: "accepted", issue, proposal: { text: "x" } }),
      act("a2", { cursor: 2, type: "set_stage", status: "rejected", reason: "other_project", issue, proposal: { stage: "Done" } }),
    ]);
    expect(within(list).getByText("Queued")).toBeInTheDocument();
    expect(within(list).getByText("Why: the task is not in the tracker project of this project")).toBeInTheDocument();
    expect(within(list).queryByRole("button")).toBeNull();
  });

  it("asks before a held write, and offers no confirmation when there is nothing to show", async () => {
    const { list } = await show([
      act("a1", { type: "create_issue", status: "pending_confirmation", proposal: { title: "Fix login" } }),
      act("a2", { cursor: 2, type: "set_stage", status: "pending_confirmation", proposal: { stage: "Done" } }),
    ]);
    expect(within(list).getByRole("button", { name: "Create it in the tracker" })).toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: "Change the stage" })).toBeNull();
    expect(within(list).getAllByRole("button", { name: "Do not do it" })).toHaveLength(2);
    expect(within(list).getByText("This writes to the tracker in your name. Nothing happens until you confirm.")).toBeInTheDocument();
  });

  it("speaks Russian", async () => {
    const { list } = await show([act("a1", { issue, proposal: { text: "x" } })], "ru");
    expect(within(list).getByText("Комментарий добавлен")).toBeInTheDocument();
  });

  it("shows a kind of action it does not know neutrally, never to be confirmed", async () => {
    const { list } = await show([
      act("a1", { type: "launch_rocket", proposal: { text: "words" } }),
      act("a2", { cursor: 2, type: "__proto__", status: "pending_confirmation", proposal: { title: "T" } }),
    ]);
    expect(within(list).getAllByText("Unknown action")).toHaveLength(2);
    expect(within(list).getByText("words")).toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: "Confirm" })).toBeNull();
    expect(within(list).getByRole("button", { name: "Do not do it" })).toBeInTheDocument();
  });
});
