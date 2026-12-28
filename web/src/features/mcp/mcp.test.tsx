// KIN-645: Account → MCP access — create a token, see it once, copy the ready connection, revoke.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { Me } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import type { McpToken, McpTokenList } from "./api";

const serverUrl = "https://panel.example.com/mcp";
const value = "kmcp_secretSECRET123_-x";

const laptop: McpToken = {
  id: "MT1", name: "laptop", mode: "read", allProjects: false, projects: [{ id: "P1", name: "Shop" }],
  createdAt: "2026-12-01T10:00:00Z", lastUsedAt: null, expiresAt: "2027-03-01T10:00:00Z", hint: "x4Qa", status: "active",
};
const old: McpToken = {
  ...laptop, id: "MT2", name: "old ci", mode: "act", allProjects: true, projects: [], expiresAt: null, hint: "zz9q",
  lastUsedAt: "2026-12-02T10:00:00Z", status: "expired",
};

function mcpServer(initial: McpToken[] = []) {
  let list = [...initial];
  const created: unknown[] = [];
  server.use(
    http.get("/api/auth/me", () => json<Me>(owner)),
    http.get("/api/projects", () => json([{ id: "P1", slug: "shop", name: "Shop", myRole: "owner", createdAt: "2026-12-01T00:00:00Z" }])),
    http.get("/api/mcp/tokens", () => json<McpTokenList>({ serverUrl, tokens: list })),
    http.post("/api/mcp/tokens", async ({ request }) => {
      created.push(await request.json());
      const token = { ...laptop, id: "MT9", name: "Coding agent", hint: "_-x" };
      list = [token, ...list];
      return json({ token, value, serverUrl }, 201);
    }),
    http.delete("/api/mcp/tokens/:id", ({ params }) => {
      list = list.filter((x) => x.id !== params.id);
      return new Response(null, { status: 204 });
    }),
  );
  return { created };
}

const createButton = () => screen.findByRole("button", { name: "Create token" });
const connect = () => screen.findByRole("region", { name: "Connect your agent" });

describe("MCP access (KIN-645)", () => {
  it("explains an empty list", async () => {
    mcpServer();
    const { container } = await renderApp("/account/mcp", "en");
    expect(await screen.findByRole("heading", { level: 1, name: "MCP access" })).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "No tokens yet" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("lists tokens with access, mode, hint and state", async () => {
    mcpServer([laptop, old]);
    await renderApp("/account/mcp", "en");
    const [first, second] = within(await screen.findByRole("list", { name: "Your tokens" })).getAllByRole("listitem");
    expect(first).toHaveTextContent("laptop");
    expect(first).toHaveTextContent("…x4Qa");
    expect(first).toHaveTextContent("Read only");
    expect(first).toHaveTextContent("Shop");
    expect(first).toHaveTextContent("Not used yet");
    expect(second).toHaveTextContent("Read and actions");
    expect(second).toHaveTextContent("All your projects");
    expect(second).toHaveTextContent("Expired");
    expect(second).toHaveTextContent("Never expires");
  });

  it("creates with the defaults in one press, moves focus to Connect and shows the Claude Code command", async () => {
    const { created } = mcpServer();
    const user = userEvent.setup();
    const { container, client } = await renderApp("/account/mcp", "en");
    await user.click(await createButton());
    const block = await connect();
    expect(created).toEqual([{ name: "Coding agent", mode: "act", allProjects: true, expiresInDays: 90 }]);
    await waitFor(() => expect(within(block).getByRole("heading", { name: "Connect your agent" })).toHaveFocus());
    expect(block).toHaveTextContent("shown only once");
    expect(block).toHaveTextContent(
      `claude mcp add --transport http --scope user kindevai '${serverUrl}' --header 'Authorization: Bearer ${value}'`,
    );
    expect(screen.queryByRole("button", { name: "Create token" })).not.toBeInTheDocument();
    // The value lives in the block only: not in the query cache, storage or the address.
    expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state.data))).not.toContain(value);
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state))).not.toContain(value);
    expect(JSON.stringify({ ...localStorage, ...sessionStorage })).not.toContain(value);
    await expectAccessible(container);
  });

  it("switches between the tabs with the keyboard and copies the text of each", async () => {
    mcpServer();
    const user = userEvent.setup();
    const write = vi.spyOn(navigator.clipboard, "writeText");
    await renderApp("/account/mcp", "en");
    await user.click(await createButton());
    const block = await connect();
    expect(within(block).getAllByRole("tab").map((x) => x.textContent)).toEqual(["Claude Code", "Codex", "Other client"]);
    within(block).getByRole("tab", { name: "Claude Code" }).focus();
    await user.keyboard("{ArrowRight}");
    expect(within(block).getByRole("tab", { name: "Codex" })).toHaveAttribute("aria-selected", "true");
    expect(block).toHaveTextContent("codex mcp add kindevai");
    await user.click(within(block).getAllByRole("button", { name: "Copy code" })[0]!);
    expect(write).toHaveBeenLastCalledWith(
      `export KINDEVAI_MCP_TOKEN='${value}'\ncodex mcp add kindevai --url '${serverUrl}' --bearer-token-env-var KINDEVAI_MCP_TOKEN`,
    );
    await expectStatus("Copied");
    await user.click(within(block).getByRole("tab", { name: "Other client" }));
    expect(block).toHaveTextContent(serverUrl);
    expect(block).toHaveTextContent(`Authorization: Bearer ${value}`);
    expect(block).toHaveTextContent('"mcpServers"');
  });

  it("forgets the value once the block is closed and offers the same tabs with a placeholder", async () => {
    mcpServer();
    const user = userEvent.setup();
    const { container } = await renderApp("/account/mcp", "en");
    await user.click(await createButton());
    await user.click(within(await connect()).getByRole("button", { name: "Done, I have saved it" }));
    expect(container.innerHTML).not.toContain(value);
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Name" })).toHaveFocus());
    await user.click(screen.getByText("Connect with a token you already have"));
    expect(container).toHaveTextContent("Bearer YOUR_TOKEN");
  });

  it("says what a new token may do until read only is chosen", async () => {
    mcpServer();
    const user = userEvent.setup();
    await renderApp("/account/mcp", "en");
    const note = /will be able to create, start, stop and reorder tasks/;
    expect(await screen.findByText(note)).toBeVisible();
    await user.click(screen.getByText("Customize"));
    await user.click(screen.getByRole("checkbox", { name: "Read only" }));
    expect(screen.queryByText(note)).not.toBeInTheDocument();
  });

  it("says that a password change or ending other sessions deletes the tokens", async () => {
    mcpServer([laptop]);
    await renderApp("/account/mcp", "en");
    expect(await screen.findByText(/“end other sessions” delete your tokens too/)).toBeInTheDocument();
  });

  it.each([
    ["en", "What an agent can do", ["Read projects, tasks and task chats", "Knowledge Base", "Create tasks in the tracker, comment", "Start tasks", "Follow the project chat", "List and read the files agents returned", "Ask the project chat"], "Merge into main or dev, or approve a merge"],
    ["ru", "Что может агент", ["Видеть проекты, задачи и чаты задач", "статьи базы знаний", "Создавать задачи в трекере, комментировать", "Запускать задачи", "Следить за чатом проекта", "Получать список файлов от агентов", "Поручать чату проекта"], "Сливать в main и dev и подтверждать слияние"],
  ] as const)("lists what an agent can and cannot do (%s)", async (locale, title, can, cannot) => {
    mcpServer();
    await renderApp("/account/mcp", locale);
    const card = await screen.findByRole("region", { name: title });
    for (const text of can) expect(within(card).getByText(new RegExp(text))).toBeInTheDocument();
    expect(within(card).getByText(new RegExp(cannot))).toBeInTheDocument();
  });

  it("sends the chosen settings", async () => {
    const { created } = mcpServer();
    const user = userEvent.setup();
    await renderApp("/account/mcp", "en");
    await user.click(await screen.findByText("Customize"));
    await user.selectOptions(screen.getByRole("combobox", { name: "Expires" }), "0");
    await user.click(screen.getByRole("checkbox", { name: "Read only" }));
    await user.click(screen.getByRole("radio", { name: "Selected projects" }));
    await user.click(await createButton());
    expect(await screen.findByText("Choose at least one project.")).toBeInTheDocument();
    expect(created).toEqual([]);
    await user.click(screen.getByRole("checkbox", { name: "Shop" }));
    const name = screen.getByRole("textbox", { name: "Name" });
    await user.clear(name);
    await fill(user, name, "  laptop  ");
    await user.click(await createButton());
    await connect();
    expect(created).toEqual([{ name: "laptop", mode: "read", allProjects: false, projectIds: ["P1"], expiresInDays: 0 }]);
  });

  it("asks for a name", async () => {
    const { created } = mcpServer();
    const user = userEvent.setup();
    await renderApp("/account/mcp", "en");
    await user.clear(await screen.findByRole("textbox", { name: "Name" }));
    await user.click(await createButton());
    expect(await screen.findByText("Enter a name for the token.")).toBeInTheDocument();
    expect(created).toEqual([]);
  });

  it.each([
    ["en", 409, "token_limit", "Create token", "You already have 20 tokens. Revoke one you no longer use."],
    ["en", 403, "forbidden", "Create token", /not allowed|permission/i],
    ["ru", 409, "token_limit", "Создать токен", "У вас уже 20 токенов. Отзовите ненужный."],
  ] as const)("says why creating failed (%s, %i)", async (locale, status, code, button, text) => {
    mcpServer();
    server.use(http.post("/api/mcp/tokens", () => apiError(status, code)));
    const user = userEvent.setup();
    await renderApp("/account/mcp", locale);
    await user.click(await screen.findByRole("button", { name: button }));
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
  });

  it.each([["en", "Try again"], ["ru", "Повторить"]] as const)("offers a retry when the list cannot be loaded (%s)", async (locale, retry) => {
    mcpServer();
    server.use(http.get("/api/mcp/tokens", () => apiError(500, "internal")));
    await renderApp("/account/mcp", locale);
    expect(await screen.findByRole("button", { name: retry })).toBeInTheDocument();
  });

  it("revokes after a confirmation and keeps the focus on the list", async () => {
    mcpServer([laptop]);
    const user = userEvent.setup();
    await renderApp("/account/mcp", "en");
    await user.click(await screen.findByRole("button", { name: "Revoke token laptop" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Revoke “laptop”?" });
    await user.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await expectStatus("Token “laptop” revoked.");
    expect(await screen.findByRole("heading", { name: "No tokens yet" })).toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Your tokens" })).toHaveFocus();
  });

  it("closes the Connect block when its token is revoked", async () => {
    mcpServer();
    const user = userEvent.setup();
    const { container } = await renderApp("/account/mcp", "en");
    await user.click(await createButton());
    await connect();
    await user.click(await screen.findByRole("button", { name: "Revoke token Coding agent" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Revoke" }));
    await expectStatus("revoked");
    expect(container.innerHTML).not.toContain(value);
  });

  it("is in the user menu, in Russian too", async () => {
    mcpServer();
    const user = userEvent.setup();
    await renderApp("/account/mcp", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Доступ по MCP" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /owner/ }));
    expect(screen.getByRole("link", { name: "Доступ по MCP" })).toHaveAttribute("href", "/account/mcp");
  });
});
