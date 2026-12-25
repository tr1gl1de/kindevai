// KIN-391: the hybrid shell behind its development flag. jsdom has no layout: stubViewport answers the media queries; the
// CSS side is checked in a real browser (KIN-396).
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TaskDetail } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubContainerWidth, stubViewport } from "../../test/viewport";
import { devBuild } from "../demo/build";

vi.mock("../demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const detail = (id: string, title: string): TaskDetail => ({
  task: { id, projectId: "p1", title, state: "RUNNING", planRevision: 1, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: null, planning: null, execution: null, canManage: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
}) as TaskDetail;

function signedIn() {
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/tasks/t1", () => json(detail("t1", "Add login"))),
    http.get("/api/tasks/t2", () => json(detail("t2", "Export CSV"))),
  );
}

describe("workbench (KIN-391)", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
    vi.mocked(devBuild).mockReturnValue(true);
  });

  it("is the classic frame only when this browser chose it", async () => {
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/?shell=classic");
    expect(await screen.findByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Open tasks" })).toBeNull();
  });

  it("KIN-564: a menu choice survives a new session, a link's ?shell=classic does not", async () => {
    restore = stubViewport(1440);
    signedIn();
    sessionStorage.removeItem("kindevai.shell");
    await renderApp("/?shell=classic");
    expect(await screen.findByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(sessionStorage.getItem("kindevai.shell")).toBe("classic");
    expect(localStorage.getItem("kindevai.shell")).toBeNull();
  });

  it("KIN-564: a choice kept by an earlier version is honoured and not deleted on read", async () => {
    restore = stubViewport(1440);
    signedIn();
    sessionStorage.removeItem("kindevai.shell");
    localStorage.setItem("kindevai.shell", "classic");
    await renderApp("/");
    expect(await screen.findByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(localStorage.getItem("kindevai.shell")).toBe("classic");
  });

  it("KIN-433: the workbench frame opts in to compact density by itself", async () => {
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/?shell=ide");
    await waitFor(() => expect(document.querySelector(".workbench")).not.toBeNull());
    expect(document.querySelector(".workbench")).toHaveAttribute("data-density", "compact");
    expect(document.querySelector(".shell")).toBeNull();
  });

  it("comes back with ?shell=ide, with rail, panels, tabs and status line", async () => {
    restore = stubViewport(1440);
    signedIn();
    const { container } = await renderApp("/?shell=ide");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    expect(within(tabs).getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.getByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
    // The right panel is the talk on a task; elsewhere it starts closed, its toggle says so.
    // (Until the projects are read an Owner is taken to manage one, KIN-657.)
    await waitFor(() => expect(screen.getByRole("button", { name: "Right panel (Alt+2)" })).toHaveAttribute("aria-pressed", "false"));
    expect(screen.getByRole("contentinfo", { name: "Status" })).toHaveTextContent("Nothing waits for you");
    expect(sessionStorage.getItem("kindevai.shell")).toBe("ide");
    await expectAccessible(container);
  });

  it("is on by default, also in a production build", async () => {
    vi.mocked(devBuild).mockReturnValue(false);
    sessionStorage.removeItem("kindevai.shell");
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/");
    expect(await screen.findByRole("navigation", { name: "Open tasks" })).toBeInTheDocument();
  });

  // KIN-401 + KIN-396: the way between the views is in the user menu, in both directions, and stays chosen.
  it("lets the user leave for the old view and come back from the user menu", async () => {
    restore = stubViewport(1440);
    signedIn();
    sessionStorage.removeItem("kindevai.shell"); // the suites' default is the classic frame; this one starts from a fresh browser
    const user = userEvent.setup();
    await renderApp("/");
    expect(await screen.findByRole("navigation", { name: "Open tasks" })).toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "Back to the old view" }));
    await waitFor(() => expect(screen.queryByRole("navigation", { name: "Open tasks" })).toBeNull());
    expect(await screen.findByRole("navigation", { name: "Main" })).toBeInTheDocument();
    await waitFor(() => expect(localStorage.getItem("kindevai.shell")).toBe("classic")); // the menu: kept for good
    await user.click(screen.getByRole("button", { name: /User menu/ }));
    await user.click(await screen.findByRole("link", { name: "Try the new view" }));
    expect(await screen.findByRole("navigation", { name: "Open tasks" })).toBeInTheDocument();
    await waitFor(() => expect(localStorage.getItem("kindevai.shell")).toBeNull());
  });

  it("keeps the page's query and hash when switching", async () => {
    restore = stubViewport(1440);
    signedIn();
    sessionStorage.setItem("kindevai.shell", "classic");
    const user = userEvent.setup();
    await renderApp("/tasks?state=RUNNING#top");
    await user.click(await screen.findByRole("button", { name: /User menu/ }));
    const link = await screen.findByRole("link", { name: "Try the new view" });
    expect(link).toHaveAttribute("href", "/tasks?state=RUNNING&shell=ide#top");
  });

  it("leads the talk's address to the task in the classic view", async () => {
    restore = stubViewport(1440);
    signedIn();
    sessionStorage.setItem("kindevai.shell", "classic");
    await renderApp("/tasks/t1/talk");
    expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
  });

  it("keeps the classic shell on phones", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(390);
    signedIn();
    await renderApp("/");
    expect(await screen.findByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Open tasks" })).toBeNull();
  });

  it("opens a tab per task, remembers them, and closing the current one goes to its neighbour", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t2", title: "Export CSV" }]));
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/tasks/t1");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    const t1 = await within(tabs).findByRole("link", { name: "Add login" });
    expect(t1).toHaveAttribute("aria-current", "page");
    expect(within(tabs).getAllByRole("link").map((l) => l.textContent)).toEqual(["Overview", "Export CSV", "Add login"]);
    await userEvent.click(within(tabs).getByRole("button", { name: "Close Add login" }));
    await waitFor(() => expect(within(tabs).getByRole("link", { name: "Export CSV" })).toHaveAttribute("aria-current", "page"));
    expect(JSON.parse(localStorage.getItem(`kindevai.workbench.tabs.${owner.id}`)!)).toEqual([{ id: "t2", title: "Export CSV" }]);
  });

  it("KIN-635: closing a tab the page does not show hands the focus to its neighbour's tab", async () => {
    restore = stubViewport(1440);
    signedIn();
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t1", title: "Add login" }, { id: "t2", title: "Export CSV" }]));
    const user = userEvent.setup();
    await renderApp("/?shell=ide");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    await user.click(within(tabs).getByRole("button", { name: "Close Add login" }));
    await waitFor(() => expect(within(tabs).getByRole("link", { name: /Export CSV/ })).toHaveFocus());
    await user.click(within(tabs).getByRole("button", { name: "Close Export CSV" }));
    await waitFor(() => expect(within(tabs).getByRole("link", { name: "Overview" })).toHaveFocus());
  });

  it("KIN-635: after \"close the other tabs\" the focus is on the current tab", async () => {
    restore = stubViewport(1440);
    signedIn();
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, JSON.stringify([{ id: "t2", title: "Export CSV" }, { id: "t1", title: "Add login" }]));
    const user = userEvent.setup();
    await renderApp("/tasks/t1?shell=ide");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    await user.click(await within(tabs).findByRole("button", { name: "All open tasks" }));
    await user.click(await screen.findByRole("menuitem", { name: "Close the other tabs" }));
    await waitFor(() => expect(within(tabs).getByRole("link", { name: /Add login/ })).toHaveFocus());
  });

  it("folds panels with the toggles and Alt+1, Alt+2, Alt+0, and remembers the choice", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/");
    const left = await screen.findByRole("button", { name: "Left panel (Alt+1)" });
    expect(left).toHaveAttribute("aria-pressed", "true");
    fireEvent.keyDown(window, { key: "1", code: "Digit1", altKey: true });
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Projects and tasks" })).toBeNull());
    expect(localStorage.getItem(`kindevai.workbench.leftOpen.${owner.id}`)).toBe("false");
    // Away from a task the right panel starts closed: with both folded, Alt+0 opens both.
    expect(screen.queryByRole("complementary", { name: "Task panel" })).toBeNull();
    fireEvent.keyDown(window, { key: "0", code: "Digit0", altKey: true });
    expect(await screen.findByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
    expect(screen.getByRole("complementary", { name: "Task panel" })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "0", code: "Digit0", altKey: true });
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task panel" })).toBeNull());
    await userEvent.click(screen.getByRole("button", { name: "Right panel (Alt+2)" }));
    expect(await screen.findByRole("complementary", { name: "Task panel" }, { timeout: 15_000 })).toBeInTheDocument();
  });

  it("changes a panel's width with the splitter's keys, within its bounds, and remembers it", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/");
    const split = await screen.findByRole("separator", { name: "Width of the left panel" });
    expect(split).toHaveAttribute("aria-valuenow", "260");
    split.focus();
    await userEvent.keyboard("{ArrowRight}{ArrowRight}");
    expect(split).toHaveAttribute("aria-valuenow", "292");
    await userEvent.keyboard("{End}");
    expect(split).toHaveAttribute("aria-valuenow", "440");
    expect(localStorage.getItem(`kindevai.workbench.left.${owner.id}`)).toBe("440");
    await userEvent.keyboard("{Enter}");
    expect(screen.queryByRole("complementary", { name: "Projects and tasks" })).toBeNull();
  });

  it("shows one side panel at a time below 1280 px", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(1100);
    signedIn();
    await renderApp("/");
    expect(await screen.findByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Task panel" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Right panel (Alt+2)" }));
    expect(await screen.findByRole("complementary", { name: "Task panel" }, { timeout: 15_000 })).toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Projects and tasks" })).toBeNull();
    await act(async () => {});
  });

  it("opens search with a double Shift, as in Rider", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    const page = stubViewport(1440);
    const box = stubContainerWidth(600); // the palette's list measures itself
    restore = () => {
      box.restore();
      page();
    };
    signedIn();
    await renderApp("/");
    await screen.findByRole("navigation", { name: "Open tasks" });
    fireEvent.keyUp(window, { key: "Shift", code: "ShiftLeft", timeStamp: 1000 });
    fireEvent.keyUp(window, { key: "Shift", code: "ShiftLeft", timeStamp: 1200 });
    expect(await screen.findByRole("dialog", { name: "Search" })).toBeInTheDocument();
  });

  it("leaves Alt+digit and Shift alone while typing in a field", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/");
    await screen.findByRole("complementary", { name: "Projects and tasks" });
    const field = document.createElement("input");
    document.body.append(field);
    fireEvent.keyDown(field, { key: "¡", code: "Digit1", altKey: true });
    fireEvent.keyUp(field, { key: "Shift", code: "ShiftLeft", timeStamp: 1000 });
    fireEvent.keyUp(field, { key: "Shift", code: "ShiftLeft", timeStamp: 1100 });
    expect(screen.getByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
    field.remove();
  });

  it("survives broken remembered values and hands the focus to the toggle when a panel folds", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    localStorage.setItem(`kindevai.workbench.tabs.${owner.id}`, "null");
    localStorage.setItem(`kindevai.workbench.left.${owner.id}`, JSON.stringify("wide"));
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/");
    const split = await screen.findByRole("separator", { name: "Width of the left panel" });
    expect(split).toHaveAttribute("aria-valuenow", "260");
    split.focus();
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(screen.getByRole("button", { name: "Left panel (Alt+1)" })).toHaveFocus());
  });

  it("adds no tab for a task that cannot be read", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(1440);
    signedIn();
    server.use(http.get("/api/tasks/gone", () => apiError(404, "not_found")));
    await renderApp("/tasks/gone");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    await screen.findByRole("heading", { level: 1 });
    expect(within(tabs).getAllByRole("link").map((l) => l.textContent)).toEqual(["Overview"]);
  });

  it("keeps the frame and the page when the window crosses 1024 px", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    const view = stubViewport(1440);
    restore = view;
    signedIn();
    await renderApp("/");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    expect(screen.getByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
    act(() => view.resize(390));
    // The same elements: nothing was mounted again; the side panels give way to the page.
    expect(screen.getByRole("navigation", { name: "Open tasks" })).toBe(tabs);
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Projects and tasks" })).toBeNull());
    act(() => view.resize(1440));
    expect(await screen.findByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
  });

  describe("the project's chat in the right panel (KIN-542)", () => {
    const project = (myRole: string) => ({ id: "p1", slug: "web", name: "Web", myRole, createdAt: "2026-12-15T10:00:00Z" });
    function serveProject(myRole: string) {
      server.use(
        http.get("/api/auth/me", () => json(myRole === "owner" ? owner : { ...owner, id: "u2", login: "bob", role: "user" })),
        http.get("/api/projects", () => json([project(myRole)])),
        http.get("/api/projects/p1", () => json(project(myRole))),
        http.get("/api/projects/p1/orchestrator/messages", () => json({ messages: [], nextBefore: 0 })),
      );
    }

    it("shows a manager the chat in the right pane, and leads the chat's own address there", async () => {
      restore = stubViewport(1440);
      serveProject("owner");
      sessionStorage.removeItem("kindevai.shell");
      await renderApp("/projects/p1/chat");
      const right = await screen.findByRole("complementary", { name: "Task panel" }, { timeout: 15_000 });
      expect(await within(right).findByRole("textbox", { name: "Message to the orchestrator" }, { timeout: 15_000 })).toBeInTheDocument();
      // On the computer the pane holds it: the project page offers no second "Chat" button.
      expect(screen.queryByRole("link", { name: "Chat" })).toBeNull();
    });

    it("keeps the runner card for a member", async () => {
      restore = stubViewport(1440);
      serveProject("member");
      sessionStorage.removeItem("kindevai.shell");
      localStorage.setItem("kindevai.workbench.rightOpenElsewhere.u2", "true");
      await renderApp("/projects/p1");
      await screen.findByRole("heading", { level: 1, name: "Web" }, { timeout: 15_000 });
      const right = await screen.findByRole("complementary", { name: "Task panel" }, { timeout: 15_000 });
      expect(within(right).queryByRole("textbox", { name: "Message to the orchestrator" })).toBeNull();
      expect(screen.queryByRole("link", { name: "Chat" })).toBeNull();
    });

    it("is the full page where there is no panel (narrow)", async () => {
      restore = stubViewport(390);
      serveProject("owner");
      await renderApp("/projects/p1/chat");
      expect(await screen.findByRole("textbox", { name: "Message to the orchestrator" }, { timeout: 15_000 })).toBeInTheDocument();
      expect(screen.getByRole("heading", { level: 1, name: "Project chat" })).toBeInTheDocument();
    });
  });
});

// The floating skeleton: the rail, the side panels and the centre are rounded cards with a gap between them instead of
// divider lines; buttons and one-line fields are pills; the main action of the workbench is a dark pill. jsdom has no
// layout, so the stylesheets are the contract here and the screenshots (make test-visual) show the result.
describe("workbench skeleton: floating panels and pills", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  const read = (path: string) => readFileSync(fileURLToPath(new URL(path, import.meta.url)), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const wb = read("./workbench.css");
  const tokens = read("../../styles/tokens.css");
  /** The declarations of the first rule whose selector list is exactly `selector`. */
  const rule = (css: string, selector: string) => {
    const m = new RegExp(`(?:^|[}\\s])${selector.replace(/[.[\]>()*:"=]/g, "\\$&")}\\s*\\{([^}]*)\\}`).exec(css);
    if (!m) throw new Error(`${selector} not found`);
    return m[1]!;
  };

  it("draws the rail, both side panels and the centre as floating panels", async () => {
    sessionStorage.setItem("kindevai.shell", "ide");
    restore = stubViewport(1440);
    signedIn();
    await renderApp("/");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    await userEvent.click(screen.getByRole("button", { name: "Right panel (Alt+2)" }));
    const right = await screen.findByRole("complementary", { name: "Task panel" });
    const panels = [screen.getByRole("navigation", { name: "Main" }), screen.getByRole("complementary", { name: "Projects and tasks" }), right, tabs.closest(".wb-centre")!];
    for (const p of panels) expect(p).toHaveClass("wb-float");
  });

  it("separates the panels by a gap, never by divider lines, and rounds them with the largest tier", () => {
    expect(rule(wb, ".workbench")).toMatch(/gap:\s*var\(--frame-gap\)/);
    expect(rule(wb, ".workbench")).toMatch(/padding:[^;]*var\(--frame-gap\)/);
    const float = rule(wb, ".wb-float");
    expect(float).toMatch(/border-radius:\s*var\(--radius-xl\)/);
    expect(float).toMatch(/box-shadow:\s*var\(--shadow-panel\)/);
    expect(float).toMatch(/overflow:\s*hidden/);
    for (const sel of [".wb-rail", ".wb-left", ".wb-right", ".wb-top", ".wb-status", ".wb-tabs"]) {
      expect([sel, rule(wb, sel)]).not.toEqual([sel, expect.stringMatching(/border-(right|left|top|bottom):\s*1px/)]);
    }
    expect(tokens).toMatch(/--frame-gap:\s*var\(--space-8\)/);
    expect(tokens).toMatch(/--shadow-panel:/);
  });

  it("keeps the radii a little smaller than before: dialogs and panels at 20 px, 16 px in compact", () => {
    const comfy = tokens.split("@media")[0]!;
    expect(comfy).toMatch(/--radius-xl:\s*20px/);
    expect(tokens).toMatch(/\[data-density="compact"\][^{]*\{[^}]*--radius-xl:\s*16px/);
  });
});
