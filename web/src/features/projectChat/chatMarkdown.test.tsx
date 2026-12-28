// KIN-698: the orchestrator's answers are Markdown in both chats; people's lines and platform messages stay text.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { ProjectChatMessage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { MAX_CHARS } from "../../ui/markdownLimits";
import { OrchestratorChat } from "./OrchestratorChat";

const at = "2026-12-16T10:00:00Z";
const line = (id: string, cursor: number, role: ProjectChatMessage["role"], text: string, over: Partial<ProjectChatMessage> = {}): ProjectChatMessage =>
  ({ id, cursor, role, text, createdAt: at, ...over });

const answer = [
  "## Plan",
  "- first",
  "- second",
  "",
  "1. one",
  "",
  "| Area | State |",
  "|---|---|",
  "| api | done |",
  "",
  "```go",
  "func main() {}",
  "```",
  "",
  "See [the docs](https://example.com/docs) and KIN-12.",
  "Next line.",
].join("\n");

async function show(projectId: string | null, messages: ProjectChatMessage[], lng: Locale = "en") {
  const base = projectId === null ? "/api/orchestrator" : `/api/projects/${projectId}/orchestrator`;
  server.use(
    http.get(`${base}/messages`, () => json({ nextBefore: 0, messages: [...messages].reverse() })),
    http.get(`${base}/actions`, () => json({ nextBefore: 0, actions: [] })),
    http.get(`${base}/live`, () => json({ running: false, toolsNext: 0 })),
    http.get("/api/blockers", () => json({ generatedAt: at, blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
    http.get("/api/projects", () => json([{ id: "p1", name: "Shop", myRole: "owner" }])),
  );
  const i18n = await createI18n({ lng });
  await loadFullCatalogue(i18n);
  return render(
    <QueryClientProvider client={createQueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter><OrchestratorChat projectId={projectId} userId="u1" /></MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
}

const log = () => screen.findByRole("log");

describe.each([["project", "p1"], ["main", null]] as const)("the orchestrator's answer in the %s chat", (_name, projectId) => {
  it("draws headings, lists, tables, code and links", async () => {
    await show(projectId, [line("m1", 1, "assistant", answer)]);
    const chat = await log();
    expect(await within(chat).findByRole("heading", { name: "Plan" })).toBeInTheDocument();
    expect(within(chat).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["first", "second", "one"]);
    expect(within(chat).getByRole("cell", { name: "done" })).toBeInTheDocument();
    expect(chat.querySelector(".code-block-language")).toHaveTextContent("go");
    expect(within(chat).getByRole("button", { name: "Copy code" })).toBeInTheDocument();
    expect(within(chat).getByRole("link", { name: /the docs/ })).toHaveAttribute("href", "https://example.com/docs");
    expect(within(chat).getByRole("link", { name: "KIN-12" })).toHaveAttribute("href", "/issues/KIN-12");
    // A single newline stays a line break, as the plain text showed it.
    expect(chat.querySelector(".message-answer br")).not.toBeNull();
  });
});

describe("what the chat never does with a model's words", () => {
  it("keeps raw HTML as text, makes no dangerous link and loads no image", async () => {
    await show("p1", [line("m1", 1, "assistant",
      "<img src=x onerror=alert(1)><script>alert(2)</script>\n\n[js](javascript:alert(1)) [data](data:text/html,x) [rel](/settings)\n\n![pic](https://example.com/p.png)")]);
    const chat = await log();
    await within(chat).findByText("pic");
    expect(chat.querySelector("img, script, .message-answer a")).toBeNull();
    expect(chat).toHaveTextContent("<script>alert(2)</script>");
  });

  it("shows a text over the budgets as it is", async () => {
    await show("p1", [line("m1", 1, "assistant", `**bold** ${"a ".repeat(MAX_CHARS / 2)}`)]);
    const chat = await log();
    await within(chat).findByText(/^\*\*bold\*\*/);
    expect(chat.querySelector("pre.md-plain")).not.toBeNull();
  });
});

describe("what gets no Markdown", () => {
  it("leaves people's lines and platform messages as text", async () => {
    const text = "**bold** [x](https://example.com) KIN-7";
    await show("p1", [
      line("m1", 1, "user", text, { authorId: "u1" }),
      line("m2", 2, "user", "# other", { authorId: "u2" }),
      line("m3", 3, "system", "## old summary"),
      line("m4", 4, "system", "x", { code: "task_completed", params: { untrusted: { title: "**t**", summary: "## s" } } }),
      line("m5", 5, "assistant", "Not covered in this answer: [Shop](https://evil.example) (no machine).", { code: "uncovered" }),
    ]);
    const chat = await log();
    expect(await within(chat).findByText(text)).toBeInTheDocument();
    expect(within(chat).getByText("# other")).toBeInTheDocument();
    expect(within(chat).getByText("## old summary")).toBeInTheDocument();
    expect(within(chat).getByText("**t**")).toBeInTheDocument();
    expect(within(chat).getByText(/^Not covered in this answer: \[Shop\]/)).toBeInTheDocument();
    expect(chat.querySelector(".md")).toBeNull();
    expect(within(chat).queryByRole("heading")).toBeNull();
  });
});

describe.each(["en", "ru"] as const)("accessibility (%s)", (lng) => {
  it("has no violations with a full answer, and names the copy button", async () => {
    const { container } = await show("p1", [line("m1", 1, "assistant", answer)], lng);
    expect(await screen.findByRole("button", { name: lng === "en" ? "Copy code" : "Копировать код" })).toBeInTheDocument();
    await expectAccessible(container);
  });
});
