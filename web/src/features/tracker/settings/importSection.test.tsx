// KIN-252: the import of open YouTrack issues on the Tracker tab: preview with the column of each state and what is
// left out, the import with its progress, a stopped import that continues; hidden when there is nothing to import.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it } from "vitest";
import type { Me, Project, StartImportRequest, TrackerImport, TrackerImportStatus, TrackerSettings } from "../../../api/types";
import type { Locale } from "../../../i18n";
import { primaryOverflow } from "../../../test/hierarchy";
import { apiError, json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../../test/render";

const web: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };
const bob: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
const settings: TrackerSettings = {
  projectId: "p1", provider: "local", key: "WEB", keyLocked: false, version: 11, stateMap: {}, defaultStateMap: {},
  columns: [
    { id: "c1", name: "Backlog", position: 0, category: "backlog", count: 0 },
    { id: "c2", name: "To do", position: 1, category: "todo", count: 0 },
    { id: "c3", name: "In progress", position: 2, category: "in_progress", count: 0 },
    { id: "c6", name: "Done", position: 3, category: "done", count: 0 },
  ],
};

const none = { found: 0, pending: 0, imported: 0, existing: 0, deleted: 0, skipped: 0, attachments: 0, comments: 0, commentsSkipped: 0, labelsSkipped: 0, textsCut: 0, links: 0, linksSkipped: 0 };
const imp = (more: Partial<TrackerImport>): TrackerImport => ({
  id: "im1", state: "ready", sourceProject: "SHOP", canContinue: false, truncated: false, counts: none, states: [], skipped: [],
  createdAt: "2026-12-12T09:00:00Z", ...more,
});
const ready = imp({
  counts: { ...none, found: 9, pending: 5, existing: 2, deleted: 1, skipped: 1, attachments: 3 },
  states: [{ name: "", count: 1, columnId: "c1" }, { name: "Open", count: 4, columnId: "c2" }],
  skipped: [{ key: "SHOP-4", reason: "restricted" }],
});

let current: TrackerImportStatus;
let reads: string[];
let starts: StartImportRequest[];

beforeEach(() => {
  current = { available: true, sourceProject: "SHOP", import: null };
  reads = [];
  starts = [];
});

async function open({ me = owner, locale = "en", provider = "local" }: { me?: Me; locale?: Locale; provider?: TrackerSettings["provider"] } = {}) {
  const project = { ...web, myRole: me === owner ? web.myRole : ("member" as const) };
  const act = (state: TrackerImport) => () => {
    current = { ...current, import: state };
    return json(current, 202);
  };
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/projects/p1/tracker", () => json({ ...settings, provider })),
    http.get("/api/projects/p1/tracker/import", ({ request }) => {
      reads.push(request.url);
      return json(current);
    }),
    http.post("/api/projects/p1/tracker/import/preview", act(imp({ state: "previewing" }))),
    http.post("/api/projects/p1/tracker/import/cancel", act(imp({ state: "cancelled", counts: { ...none, imported: 2, pending: 3 } }))),
    http.post("/api/projects/p1/tracker/import/start", async ({ request }) => {
      starts.push((await request.json()) as StartImportRequest);
      return act(imp({ state: "importing", counts: { ...none, imported: 1, pending: 4 } }))();
    }),
  );
  const r = await renderApp("/projects/p1/tracker", locale);
  await screen.findByRole("heading", { level: 2, name: locale === "ru" ? "Трекер задач" : "Task tracker" });
  return r;
}

const card = () => screen.findByRole("region", { name: "Import from YouTrack" });

describe("import from YouTrack (KIN-252)", () => {
  it("checks first, lets the person choose columns, imports and reports the result", async () => {
    const { container } = await open();
    const user = userEvent.setup();
    const section = await card();
    expect(section).toHaveTextContent(/open issues of the YouTrack project SHOP/);
    await user.click(within(section).getByRole("button", { name: "Check open issues" }));
    expect(await within(section).findByText(/Reading open issues/)).toBeInTheDocument();

    current = { ...current, import: ready };
    expect(await within(section).findByText("5 open issues of SHOP can be imported.")).toBeInTheDocument();
    await expectStatus("The open issues are checked.");
    expect(section).toHaveTextContent(/2 issues are already on the board/);
    expect(section).toHaveTextContent(/Attachments: 3 files stay in YouTrack/);
    expect(section).toHaveTextContent(/SHOP-4: visible only to some people/);
    expect(within(section).getByLabelText("No state (1)")).toHaveDisplayValue("Backlog");
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);

    await user.selectOptions(within(section).getByLabelText("Open (4)"), "In progress");
    await user.click(within(section).getByRole("button", { name: "Import 5 issues" }));
    const bar = await within(section).findByRole("progressbar", { name: "Creating cards" });
    expect(bar).toHaveAttribute("aria-valuetext", "1 of 5");
    expect(starts).toEqual([{ importId: "im1", stateColumns: { "": "c1", Open: "c3" } }]);

    current = { ...current, import: imp({ state: "completed", counts: { ...none, imported: 5, comments: 7, links: 2, linksSkipped: 1 } }) };
    expect(await within(section).findByText("Cards created: 5. Comments: 7. Links: 2.")).toBeInTheDocument();
    await expectStatus("The import is finished.");
    expect(section).toHaveTextContent(/1 link is left out/);
    expect(within(section).getByRole("link", { name: "Open the board" })).toHaveAttribute("href", "/projects/p1/board");
    await expectAccessible(container);
    const n = reads.length;
    await new Promise((r) => setTimeout(r, 0));
    expect(reads.length).toBe(n); // a finished import is not polled
  });

  it("continues a stopped import and cancels a running one", async () => {
    current.import = imp({ state: "failed", canContinue: true, error: "source_unavailable", counts: { ...none, imported: 2, pending: 3 } });
    await open();
    const user = userEvent.setup();
    const section = await card();
    expect(section).toHaveTextContent(/YouTrack did not answer/);
    expect(section).toHaveTextContent(/3 issues are not imported yet/);
    await user.click(within(section).getByRole("button", { name: "Continue the import" }));
    await within(section).findByRole("progressbar");
    expect(starts).toEqual([{ importId: "im1" }]);
    await user.click(within(section).getByRole("button", { name: "Cancel" }));
    expect(await within(section).findByText("Cancelled")).toBeInTheDocument();
  });

  it("says when the import changed meanwhile and shows the current one", async () => {
    current.import = ready;
    await open();
    const section = await card();
    server.use(
      http.post("/api/projects/p1/tracker/import/start", () => {
        current = { ...current, import: imp({ state: "importing", counts: { ...none, pending: 5 } }) };
        return apiError(409, "conflict");
      }),
    );
    await userEvent.setup().click(within(section).getByRole("button", { name: "Import 5 issues" }));
    expect(await within(section).findByRole("alert")).toHaveTextContent("The import changed in the meantime.");
    expect(await within(section).findByRole("progressbar")).toBeInTheDocument();
  });

  it("offers nothing to import when every open issue is on the board", async () => {
    current.import = imp({ counts: { ...none, found: 2, existing: 2 } });
    await open();
    const section = await card();
    expect(section).toHaveTextContent("There is nothing new to import from SHOP.");
    expect(within(section).queryByRole("button", { name: /^Import/ })).toBeNull();
  });

  it("is in Russian too", async () => {
    current.import = ready;
    const { container } = await open({ locale: "ru" });
    const section = await screen.findByRole("region", { name: "Импорт из YouTrack" });
    expect(section).toHaveTextContent("Можно импортировать 5 открытых задач из SHOP.");
    expect(within(section).getByLabelText("Open (4)")).toHaveDisplayValue("К выполнению");
    expect(within(section).getByRole("button", { name: "Импортировать 5 задач" })).toBeEnabled();
    await expectAccessible(container);
  });

  it("is hidden for a project without YouTrack", async () => {
    current = { available: false, reason: "not_linked", import: null };
    await open();
    await waitFor(() => expect(reads.length).toBeGreaterThan(0));
    expect(screen.queryByRole("region", { name: "Import from YouTrack" })).toBeNull();
  });

  it.each([
    ["a project on YouTrack", { provider: "youtrack" as const }],
    ["a member", { me: bob }],
  ])("is neither shown nor asked for in %s's view", async (_, opts) => {
    await open(opts);
    await screen.findByRole("region", { name: "Built-in board" });
    expect(screen.queryByRole("region", { name: "Import from YouTrack" })).toBeNull();
    expect(reads).toEqual([]);
  });
});
