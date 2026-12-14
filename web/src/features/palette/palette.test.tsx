// KIN-283: the command palette in the whole app.
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it } from "vitest";
import type { Me, Project, Runner, TaskListItem } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { stubContainerWidth } from "../../test/viewport";

const member: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const web: Project = { id: "p1", slug: "web", name: "Web shop", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };
const task = (n: number, title: string): TaskListItem => ({
  id: `t${n}`, projectId: "p1", title, issue: { provider: "local", key: `WEB-${n}` }, state: "AWAITING_APPROVAL", planRevision: 1,
  createdAt: "2026-12-07T10:00:00Z", updatedAt: "2026-12-07T10:00:00Z",
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
});
const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "build-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-12-01T10:00:00Z", approvedAt: "2026-12-01T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-07T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-07T10:00:00Z", capabilities: null,
};

let calls: string[];
function as(me: Me, myRole: Project["myRole"] = "owner") {
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([{ ...web, myRole }])),
    http.get("/api/tasks", () => json({ tasks: [task(1, "Add card payments"), task(2, "Fix the footer")], total: { ms: 0, status: "none" } })),
    http.get("/api/runners", () => (me.role === "owner" ? json([runner]) : apiError(403, "forbidden"))),
  );
}
beforeEach(() => {
  calls = [];
  // cmdk measures its list and brings the chosen row into view; jsdom can do neither.
  const size = stubContainerWidth(600);
  Element.prototype.scrollIntoView ??= () => {};
  const note = ({ request }: { request: Request }) => void calls.push(`${request.method} ${new URL(request.url).pathname}`);
  server.events.removeAllListeners();
  server.events.on("request:start", note);
  return () => {
    size.restore();
    server.events.removeAllListeners();
  };
});

// The page first: in a browser the page under a dialog is inert, in jsdom its heading would take the focus late.
const button = async (name = "Search") => {
  await waitFor(() => expect(screen.getByRole("heading", { level: 1 })).toBeInTheDocument());
  return screen.getByRole("button", { name: `${name} Ctrl K` }); // the shortcut is part of the name
};
async function openPalette(name = "Search") {
  const user = userEvent.setup();
  await user.click(await button(name));
  const dialog = await screen.findByRole("dialog", { name });
  return { user, dialog, field: within(dialog).getByRole("combobox") };
}
const options = (dialog: HTMLElement) => within(dialog).getAllByRole("option");
const ctrlK = (el: Element | Window = document.body, init: KeyboardEventInit = {}) =>
  fireEvent.keyDown(el, { key: "k", code: "KeyK", ctrlKey: true, ...init });

describe("what the palette finds", () => {
  it("offers the Owner recent tasks, quick actions, projects, machines and pages", async () => {
    as(owner);
    await renderApp("/projects");
    const { dialog, field } = await openPalette();
    expect(field).toHaveFocus();
    await within(dialog).findByRole("option", { name: /WEB-1 · Add card payments/ });
    expect(within(dialog).getAllByRole("group").map((g) => g.getAttribute("aria-labelledby") && document.getElementById(g.getAttribute("aria-labelledby")!)?.textContent))
      .toEqual(["Recent tasks", "Quick actions", "Projects", "Machines", "Pages"]);
    const to = options(dialog).map((o) => o.getAttribute("href"));
    expect(to).toEqual(expect.arrayContaining(["/tasks/t1", "/tasks?new=1", "/machines/add", "/projects/p1", "/machines/r1", "/board", "/network"]));
    await expectAccessible(dialog);
  });

  it("shows a member only what the server gives them, and does not ask for the machines", async () => {
    as(member, "viewer" as Project["myRole"]);
    await renderApp("/projects");
    const { dialog } = await openPalette();
    await within(dialog).findByRole("option", { name: /WEB-1/ });
    const to = options(dialog).map((o) => o.getAttribute("href") ?? "");
    expect(to.filter((a) => /^\/(machines|settings|users|network|audit|agents|github-runners|integrations)/.test(a))).toEqual([]);
    expect(to).not.toContain("/tasks?new=1");
    expect(calls).not.toContain("GET /api/runners");
  });

  it("only opens pages: every result is a link, none is a request for approval, nothing is written", async () => {
    as(owner);
    await renderApp("/projects");
    const { user, dialog, field } = await openPalette();
    await within(dialog).findByRole("option", { name: /WEB-1/ });
    for (const o of options(dialog)) {
      expect(o.tagName).toBe("A");
      expect(o.getAttribute("href")).toMatch(/^\/(?!approvals\/|api\/)/);
    }
    await fill(user, field, "card");
    expect(within(dialog).getByRole("option", { selected: true })).toHaveAttribute("href", "/tasks/t1");
    await user.keyboard("{Enter}");
    await waitFor(() => expect(calls).toContain("GET /api/tasks/t1"));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(calls.filter((c) => !c.startsWith("GET "))).toEqual([]);
  });

  it("says which list did not load, shows the others and tries again", async () => {
    as(owner);
    let up = false;
    server.use(http.get("/api/runners", () => (up ? json([runner]) : apiError(500, "internal"))));
    await renderApp("/projects");
    const { user, dialog } = await openPalette();
    expect(await within(dialog).findByText("Not loaded: Machines.")).toBeInTheDocument();
    expect(within(dialog).getByRole("option", { name: /WEB-1/ })).toBeInTheDocument();
    up = true;
    within(dialog).getByRole("button", { name: "Try again" }).focus();
    await user.keyboard("{Enter}"); // the button's own, not the chosen result's
    expect(await within(dialog).findByRole("option", { name: /build-box/ })).toBeInTheDocument();
  });

  it("does not say that nothing was found while the lists are still on their way", async () => {
    as(owner);
    let answer = () => {};
    const held = new Promise<void>((r) => (answer = r));
    server.use(http.get("/api/runners", async () => {
      await held;
      return json([runner]);
    }));
    await renderApp("/projects");
    const { user, dialog, field } = await openPalette();
    await fill(user, field, "build-box");
    expect(within(dialog).queryByText("Nothing found")).not.toBeInTheDocument();
    expect(within(dialog).getAllByRole("status").map((s) => s.textContent).join(" ")).toContain("Loading");
    answer();
    expect(await within(dialog).findByRole("option", { name: /build-box/ })).toBeInTheDocument();
  });

  it("announces the number of results, also when there are none, in Russian", async () => {
    as(owner);
    await renderApp("/projects", "ru");
    const { user, dialog, field } = await openPalette("Поиск");
    await within(dialog).findByRole("option", { name: /WEB-1/ });
    const said = () => within(dialog).getAllByRole("status").map((s) => s.textContent).join(" ");
    await fill(user, field, "footer");
    await waitFor(() => expect(said()).toContain("1 результат"));
    await fill(user, field, " нетакого");
    await waitFor(() => expect(said()).toContain("Ничего не найдено"));
    await expectAccessible(dialog);
  });
});

describe("using the palette", () => {
  it("moves with the arrows, opens with Enter and closes", async () => {
    as(owner);
    await renderApp("/projects");
    const { user, dialog } = await openPalette();
    await within(dialog).findByRole("option", { name: /WEB-1/, selected: true });
    await user.keyboard("{ArrowDown}");
    expect(within(dialog).getByRole("option", { name: /WEB-2/ })).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{ArrowDown}{Enter}"); // New task
    const title = await screen.findByRole("textbox", { name: "Title" });
    await waitFor(() => expect(title).toHaveFocus());
    expect(screen.getAllByRole("dialog")).toHaveLength(1); // the form's, not the palette's
    expect(screen.getByRole("dialog", { name: "New task" })).toBeInTheDocument();
  });

  it("asks before it leaves a page with unsaved changes", async () => {
    as(owner);
    const tracker = { projectId: "p1", provider: "local", key: "WEB", keyLocked: false, version: 1, stateMap: {}, defaultStateMap: {},
      columns: [{ id: "c1", name: "To do", category: "unstarted", wipLimit: 0, cards: 0 }] };
    server.use(http.get("/api/projects/p1", () => json(web)), http.get("/api/projects/p1/tracker", () => json(tracker)));
    await renderApp("/projects/p1/tracker");
    const user = userEvent.setup();
    const draft = await screen.findByLabelText("Project key");
    await fill(user, draft, "2");
    const { dialog, field } = await openPalette();
    await fill(user, field, "board");
    await user.keyboard("{Enter}");
    const question = await screen.findByRole("alertdialog");
    await user.click(within(question).getByRole("button", { name: "Keep editing" }));
    expect(dialog).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(draft).toHaveValue("WEB2");
  });

  it("closes on Escape and gives the focus back", async () => {
    as(owner);
    await renderApp("/projects");
    const { user } = await openPalette();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(await button()).toHaveFocus();
  });
});

describe("New task by its address", () => {
  it("keeps the project the list is filtered by, takes the focus, and leaves no trace when cancelled", async () => {
    as(owner);
    server.use(http.get("/api/projects", () => json([{ ...web, id: "p0", name: "Alpha" }, web])));
    await renderApp("/tasks?projectId=p1");
    const { user, field } = await openPalette();
    await fill(user, field, "new task");
    await user.keyboard("{Enter}");
    const title = await screen.findByRole("textbox", { name: "Title" });
    await waitFor(() => expect(title).toHaveFocus());
    const form = screen.getByRole("dialog", { name: "New task" });
    expect(within(form).getByRole("combobox", { name: "Project" })).toHaveValue("p1");
    await user.click(within(form).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "Title" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "New task" })).toHaveFocus();
  });

  it("opens no form for who may not create tasks", async () => {
    as(member, "viewer" as Project["myRole"]);
    await renderApp("/tasks?new=1");
    await screen.findByRole("link", { name: /Add card payments/ });
    expect(screen.queryByRole("textbox", { name: "Title" })).not.toBeInTheDocument();
  });
});

describe("the shortcut", () => {
  it("closes the palette from its Close button too", async () => {
    as(owner);
    await renderApp("/projects");
    const { dialog } = await openPalette();
    const close = within(dialog).getByRole("button", { name: "Close" });
    close.focus();
    expect(ctrlK(close)).toBe(false);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("opens and closes the palette, also from a text field and with a Russian layout", async () => {
    as(owner);
    await renderApp("/projects");
    await button();
    expect(ctrlK(document.body, { key: "л" })).toBe(false); // taken from the browser
    await screen.findByRole("dialog", { name: "Search" });
    ctrlK(document.activeElement!);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const text = document.body.appendChild(document.createElement("textarea"));
    ctrlK(text);
    expect(await screen.findByRole("dialog", { name: "Search" })).toBeInTheDocument();
    text.remove();
  });

  it("leaves the keys to the terminal, to an open dialog, to who handled them and to other shortcuts", async () => {
    as(owner);
    await renderApp("/projects");
    await button();
    const term = document.body.appendChild(document.createElement("div"));
    term.className = "xterm";
    const keys = term.appendChild(document.createElement("textarea"));
    keys.focus();
    expect(ctrlK(keys)).toBe(true);
    keys.blur();
    const handled = document.body.appendChild(document.createElement("textarea"));
    handled.addEventListener("keydown", (e) => e.preventDefault());
    ctrlK(handled);
    expect(ctrlK(document.body, { shiftKey: true })).toBe(true);
    expect(ctrlK(document.body, { ctrlKey: false })).toBe(true);
    expect(ctrlK(document.body, { ctrlKey: false, metaKey: true })).toBe(true); // Cmd is the Mac's
    const other = document.body.appendChild(document.createElement("dialog"));
    other.showModal();
    expect(ctrlK()).toBe(true);
    other.close();
    expect(screen.queryByRole("dialog", { name: "Search" })).not.toBeInTheDocument();
    for (const el of [term, handled, other]) el.remove();
  });
});
