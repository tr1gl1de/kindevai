// Commands of the orchestrator's chat: "/" at the start of a message offers the server's catalogue (filter, arrows, Enter,
// Escape, a tap; listbox/option with aria-activedescendant), and the platform's replies to a command are worded in the
// person's language. EN and RU, axe.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { ChatCommand, ProjectChatMessage } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { json, server } from "../../test/msw";
import { expectAccessible } from "../../test/render";
import { awaitingAnswer } from "./api";
import { OrchestratorChat } from "./OrchestratorChat";

const old = "2026-12-16T10:00:00Z";
// The catalogue as the server words it (internal/orchestrator/domain/command.go).
const catalogue: ChatCommand[] = [
  { name: "help", description: "Show the commands of this chat" },
  { name: "tasks", description: "List the latest tasks" },
  { name: "waiting", description: "List the tasks that wait for you" },
  { name: "new", description: "Create a task from the text; you confirm it on a card", argument: true },
  { name: "report", description: "Ask for a report on the topic; you confirm it on a card", argument: true },
  { name: "clear", description: "Start the conversation with the orchestrator afresh; the history stays" },
];
const msg = (id: string, cursor: number, over: Partial<ProjectChatMessage>): ProjectChatMessage =>
  ({ id, cursor, role: "system", text: "server words", createdAt: old, ...over });

async function show({ messages = [], commands = catalogue, locale = "en", projectId = "p1" }: {
  messages?: ProjectChatMessage[]; commands?: ChatCommand[]; locale?: Locale; projectId?: string | null;
} = {}) {
  const base = projectId === null ? "/api/orchestrator" : `/api/projects/${projectId}/orchestrator`;
  const posted: string[] = [];
  let asked = 0;
  server.use(
    http.get("/api/projects", () => json([{ id: "p1", name: "Shop", myRole: "owner", state: "active" }])),
    http.get("/api/projects/p1", () => json({ id: "p1", name: "Shop", myRole: "owner", state: "active" })),
    http.get("/api/blockers", () => json({ generatedAt: old, blockers: [], summary: { total: 0, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
    http.get(`${base}/messages`, () => json({ nextBefore: 0, messages: [...messages].reverse() })),
    http.get(`${base}/actions`, () => json({ actions: [], nextBefore: 0 })),
    http.get(`${base}/live`, () => json({ running: false, toolsNext: 0 })),
    http.get(`${base}/commands`, () => {
      asked++;
      return json({ commands });
    }),
    http.post(`${base}/messages`, async ({ request }) => {
      const { text } = (await request.json()) as { text: string };
      posted.push(text);
      return json(msg("sent", 99, { role: "user", text, authorId: "u1", command: text.slice(1) }), 201);
    }),
  );
  const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  const view = render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <OrchestratorChat projectId={projectId} userId="u1" />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  const box = await screen.findByRole("textbox", {}, { timeout: 15_000 });
  return { ...view, box, posted, asked: () => asked, user: userEvent.setup() };
}

const names = (list: HTMLElement) => within(list).getAllByRole("option").map((o) => o.textContent);
const active = (box: HTMLElement) => document.getElementById(box.getAttribute("aria-activedescendant") ?? "-");

describe("the menu of commands", () => {
  it("opens on a slash at the start with every command and what it does, and narrows as the name is typed", async () => {
    const { box, user, container, asked } = await show();
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(asked()).toBe(0); // the catalogue is read when it is first needed
    await user.type(box, "/");
    const list = await screen.findByRole("listbox", { name: "Commands" });
    expect(within(list).getAllByRole("option")).toHaveLength(6);
    expect(within(list).getByRole("option", { name: /\/help.*Show the commands of this chat/ })).toBeInTheDocument();
    expect(within(list).getByRole("option", { name: /\/new.*text.*Create a task; you confirm it on a card/ })).toBeInTheDocument();
    expect(box).toHaveAttribute("aria-controls", list.id);
    expect(active(box)).toBe(within(list).getAllByRole("option")[0]);
    expect(active(box)).toHaveAttribute("aria-selected", "true");
    await expectAccessible(container);

    await user.type(box, "t");
    expect(names(list).join("|")).toMatch(/^\/tasks[^|]*$/);
    await user.type(box, "x"); // no such command: nothing to offer
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(box).not.toHaveAttribute("aria-activedescendant");
    await user.clear(box);
    await user.type(box, "/R"); // the name is found in any case
    expect(names(await screen.findByRole("listbox")).join("|")).toMatch(/^\/report/);
  });

  it("says the commands in Russian, and keeps the server's words for one it has none for", async () => {
    const { box, user } = await show({ locale: "ru", commands: [...catalogue, { name: "deploy", description: "Ship it" }] });
    await user.type(box, "/");
    const list = await screen.findByRole("listbox", { name: "Команды" });
    expect(within(list).getByRole("option", { name: /\/help.*Показать команды этого чата/ })).toBeInTheDocument();
    expect(within(list).getByRole("option", { name: /\/new.*текст.*Создать задачу/ })).toBeInTheDocument();
    expect(within(list).getByRole("option", { name: /\/deploy.*Ship it/ })).toBeInTheDocument();
  });

  it("moves with the arrows, takes a command with Enter instead of sending, and closes on Escape", async () => {
    const { box, user, posted } = await show();
    await user.type(box, "/");
    const list = await screen.findByRole("listbox");
    const options = within(list).getAllByRole("option");
    await user.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}");
    expect(active(box)).toBe(options[3]);
    expect(options[3]).toHaveAttribute("aria-selected", "true");
    expect(options[0]).toHaveAttribute("aria-selected", "false");
    await user.keyboard("{ArrowUp}{ArrowUp}{ArrowUp}{ArrowUp}"); // past the first: round to the last
    expect(active(box)).toBe(options[5]);
    await user.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}"); // and past the last
    expect(active(box)).toBe(options[3]);

    await user.keyboard("{Enter}");
    expect(box).toHaveValue("/new "); // ready for its text
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(posted).toEqual([]);
    expect(box).toHaveFocus();

    await user.clear(box);
    await user.type(box, "/cl");
    await screen.findByRole("listbox");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(box).toHaveValue("/cl"); // what was typed stays
    await user.type(box, "e"); // typing on brings the list back
    expect(await screen.findByRole("listbox")).toBeInTheDocument();
    await user.keyboard("{Enter}");
    expect(box).toHaveValue("/clear");
    expect(posted).toEqual([]);
    await user.keyboard("{Enter}"); // the list is closed: Enter sends
    await waitFor(() => expect(posted).toEqual(["/clear"]));
  });

  it("sends a command typed in full at once", async () => {
    const { box, user, posted } = await show();
    await user.type(box, "/help");
    await screen.findByRole("listbox");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(posted).toEqual(["/help"]));
  });

  it("takes a command by a tap and keeps the field in focus", async () => {
    const { box, user, posted } = await show();
    await user.type(box, "/");
    await user.click(await screen.findByRole("option", { name: /\/waiting/ }));
    expect(box).toHaveValue("/waiting");
    expect(box).toHaveFocus();
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(posted).toEqual([]);
  });

  it("stays closed for a slash that is not at the start, and once the name is over", async () => {
    const { box, user, asked, posted } = await show();
    await user.type(box, "see /");
    await user.type(box, "help");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(asked()).toBe(0);
    await user.clear(box);
    await user.type(box, "/new");
    await screen.findByRole("listbox");
    await user.type(box, " Fix the login");
    expect(screen.queryByRole("listbox")).toBeNull();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(posted).toEqual(["/new Fix the login"]));
  });

  it("offers the main chat its own commands", async () => {
    const { box, user } = await show({ projectId: null, commands: catalogue.filter((c) => !c.argument) });
    await user.type(box, "/");
    expect(names(await screen.findByRole("listbox")).map((n) => n?.match(/^\/[a-z]+/)?.[0])).toEqual(["/help", "/tasks", "/waiting", "/clear"]);
  });
});

describe("the platform's replies to a command", () => {
  const typed = (text: string) => msg("m1", 1, { role: "user", authorId: "u1", text, command: text.slice(1).split(" ")[0] });

  it("lists the commands for /help in the person's language", async () => {
    const { container } = await show({ messages: [typed("/help"), msg("m2", 2, { code: "command_help", params: { command: "help" } })] });
    const reply = (await screen.findByText("Commands of this chat")).closest(".chat-notice") as HTMLElement;
    const lines = await within(reply).findAllByRole("listitem");
    expect(lines).toHaveLength(6);
    expect(lines[3]).toHaveTextContent(/\/new\s*text.*Create a task; you confirm it on a card/);
    expect(screen.queryByText("server words")).toBeNull();
    await expectAccessible(container);
  });

  it("lists them in Russian", async () => {
    await show({ locale: "ru", messages: [typed("/help"), msg("m2", 2, { code: "command_help", params: { command: "help" } })] });
    const reply = (await screen.findByText("Команды этого чата")).closest(".chat-notice") as HTMLElement;
    expect((await within(reply).findAllByRole("listitem"))[5]).toHaveTextContent(/\/clear.*Начать разговор с оркестратором заново/);
  });

  it.each([
    ["en", "Unknown command /deploy", "Send /help to see the commands."],
    ["ru", "Неизвестная команда /deploy", "Отправьте /help, чтобы увидеть команды."],
  ] as const)("names an unknown command and the way to the list (%s)", async (locale, head, todo) => {
    await show({ locale, messages: [typed("/deploy"), msg("m2", 2, { code: "command_unknown", params: { command: "deploy" } })] });
    expect(await screen.findByText(head)).toBeInTheDocument();
    expect(screen.getByText(todo)).toBeInTheDocument();
    expect(screen.queryByText("server words")).toBeNull();
  });

  it.each([
    ["en", "A new conversation starts here", "The orchestrator no longer remembers what was said above. The history stays in the chat."],
    ["ru", "Отсюда начинается новый разговор", "Оркестратор больше не помнит сказанного выше. История остаётся в чате."],
  ] as const)("says what clearing did (%s)", async (locale, head, about) => {
    await show({ locale, messages: [typed("/clear"), msg("m2", 2, { code: "chat_cleared", params: { command: "clear" } })] });
    expect(await screen.findByText(head)).toBeInTheDocument();
    expect(screen.getByText(about)).toBeInTheDocument();
  });

  it("says what a command lacks, where it works and what waits for a tap", async () => {
    await show({ messages: [
      msg("m2", 2, { code: "command_usage", params: { command: "new" } }),
      msg("m3", 3, { code: "command_unavailable", params: { command: "report" } }),
      msg("m4", 4, { code: "command_held", params: { command: "new" } }),
    ] });
    expect(await screen.findByText("/new needs a text after it")).toBeInTheDocument();
    expect(screen.getByText("For example: /new what should be done")).toBeInTheDocument();
    expect(screen.getByText("/report works only in a project's chat")).toBeInTheDocument();
    expect(screen.getByText("/new waits for your confirmation")).toBeInTheDocument();
    expect(screen.getByText("Nothing is done until you confirm it on the card.")).toBeInTheDocument();
  });

  it("lists the tasks as links to the server's ids, with their titles as plain text", async () => {
    const { container } = await show({ messages: [
      msg("m2", 2, { code: "command_tasks", params: { command: "tasks", more: true, tasks: [
        { id: "t-1", key: "KIN-7", title: "Fix <b>login</b>", group: "waiting" },
        { id: "t-2", title: "Speed up the board", group: "working" },
        { id: "t-3", title: "Newer state", group: "paused_somehow" },
      ] } }),
      msg("m3", 3, { code: "command_waiting", params: { command: "waiting" } }),
      msg("m4", 4, { code: "command_tasks", params: { command: "tasks" } }),
    ] });
    const reply = (await screen.findByText("Latest tasks")).closest(".chat-notice") as HTMLElement;
    const lines = within(reply).getAllByRole("listitem");
    expect(lines).toHaveLength(3);
    expect(within(lines[0]!).getByRole("link", { name: "Fix <b>login</b>" })).toHaveAttribute("href", "/tasks/t-1");
    expect(lines[0]).toHaveTextContent("KIN-7");
    expect(lines[0]).toHaveTextContent("Waiting");
    expect(lines[1]).toHaveTextContent("In progress");
    expect(lines[2]).not.toHaveTextContent("paused_somehow"); // a state this page does not know is not shown raw
    expect(within(reply).getByText("Not all tasks are shown.")).toBeInTheDocument();
    expect(screen.getByText("Nothing waits for you")).toBeInTheDocument();
    expect(screen.getByText("There are no tasks yet")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("names the project of a task in the main chat", async () => {
    await show({ projectId: null, messages: [msg("m2", 2, { code: "command_waiting", params: { command: "waiting", tasks: [
      { id: "t-1", title: "Approve the plan", group: "waiting", projectId: "p1" },
    ] } })] });
    const reply = (await screen.findByText("Waiting for you")).closest(".chat-notice") as HTMLElement;
    expect(await within(reply).findByText("Shop")).toBeInTheDocument();
  });

  it("does not wait for the orchestrator after a command: the platform has answered it", () => {
    const now = Date.parse(old) + 1000;
    expect(awaitingAnswer([msg("m1", 1, { role: "user", text: "hello" })], now)).toBe(true);
    expect(awaitingAnswer([msg("m1", 1, { role: "user", text: "/help", command: "help" })], now)).toBe(false);
  });
});
