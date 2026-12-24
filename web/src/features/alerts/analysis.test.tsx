import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Alert, AlertAnalysisPreview } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp, fullText } from "../../test/render";

const ci: Alert = {
  id: "C1",
  projectId: "p1",
  projectName: "Alpha",
  kind: "ci_failed",
  severity: "warning",
  subject: "acme/app dev",
  details: { conclusion: "failure" },
  state: "OPEN",
  occurrences: 1,
  firstSeenAt: "2026-11-25T10:00:00Z",
  lastSeenAt: "2026-11-25T10:20:00Z",
  ackedAt: null,
  closedAt: null,
  canManage: true,
  canSuggestAnalysis: true,
  analysisTask: null,
};

const preview: AlertAnalysisPreview = {
  summary: "Analyze alert: CI failed on acme/app dev (failure).",
  description: "Analysis task suggested from a kindevai alert.\n\n- Project: Alpha\n\nkindevai-alert-C1",
  configured: true,
  targets: [{ projectId: "p1", projectName: "Alpha", youtrackProject: "SHOP" }],
  task: null,
};

describe("analysis task from an alert (KIN-61)", () => {
  it("previews the draft and creates nothing until confirmed", async () => {
    let posted: unknown;
    let langs: string[] = [];
    let alerts: Alert[] = [ci];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json(alerts)),
      http.get("/api/alerts/C1/analysis-task", ({ request }) => {
        langs = [...langs, new URL(request.url).searchParams.get("lang") ?? ""];
        return json(preview);
      }),
      http.post("/api/alerts/C1/analysis-task", async ({ request }) => {
        posted = await request.json();
        alerts = [
          {
            ...ci,
            analysisTask: {
              projectId: "p1",
              youtrackProject: "SHOP",
              requestedAt: ci.lastSeenAt,
              createdAt: null,
            },
          },
        ];
        return json(alerts[0]);
      }),
    );
    await renderApp("/alerts");
    const user = userEvent.setup();
    const row = (await screen.findByText(fullText("CI failed on acme/app dev (checks failed)"))).closest("tr")!;
    // KIN-186: suggesting analysis is a secondary action, in the alert's "…" menu.
    await user.click(within(row).getByRole("button", { name: "More actions: CI failed on acme/app dev (checks failed)" }));
    await user.click(screen.getByRole("menuitem", { name: "Suggest analysis task" }));
    const dialog = await screen.findByRole("alertdialog", {
      name: "Create an analysis task in YouTrack?",
    });
    expect(await within(dialog).findByText(preview.summary)).toBeInTheDocument();
    expect(within(dialog).getByText(/kindevai-alert-C1/)).toBeInTheDocument();
    expect(within(dialog).getByText("Alpha → SHOP")).toBeInTheDocument();
    await expectAccessible(dialog);
    expect(langs).toEqual(["en"]);

    // Cancel creates nothing.
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(posted).toBeUndefined();

    await user.click(within(row).getByRole("button", { name: /^More actions/ }));
    await user.click(screen.getByRole("menuitem", { name: "Suggest analysis task" }));
    const again = await screen.findByRole("alertdialog");
    await user.click(await within(again).findByRole("button", { name: "Create task" }));
    await expectStatus("Analysis task requested. It appears in YouTrack in a moment.");
    expect(posted).toEqual({ language: "en", projectId: "p1" });
    await waitFor(() => expect(within(row).getByText("Analysis task requested (SHOP)")).toBeInTheDocument());
    await user.click(within(row).getByRole("button", { name: /^More actions/ }));
    expect(screen.queryByRole("menuitem", { name: "Suggest analysis task" })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
  });

  it("links the created issue and explains a missing YouTrack connection in Russian", async () => {
    const created: Alert = {
      ...ci,
      id: "C2",
      analysisTask: {
        projectId: "p1",
        youtrackProject: "SHOP",
        requestedAt: ci.lastSeenAt,
        createdAt: ci.lastSeenAt,
        issueId: "SHOP-12",
        issueUrl: "https://yt.example/issue/SHOP-12",
      },
    };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json([ci, created])),
      http.get("/api/alerts/C1/analysis-task", () => json({ ...preview, configured: false, targets: [] })),
    );
    await renderApp("/alerts", "ru");
    const link = await screen.findByRole("link", {
      name: "Задача анализа SHOP-12",
    });
    expect(link).toHaveAttribute("href", "https://yt.example/issue/SHOP-12");
    const user = userEvent.setup();
    // Only C1 offers it (C2 has its issue): its menu is the first.
    await user.click(screen.getAllByRole("button", { name: /^Другие действия/ })[0]!);
    await user.click(screen.getByRole("menuitem", { name: "Предложить задачу анализа" }));
    const dialog = await screen.findByRole("alertdialog", {
      name: "Создать задачу анализа в YouTrack?",
    });
    expect(
      await within(dialog).findByText("YouTrack не подключён. Владелец подключает его на странице «Интеграции»."),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Создать задачу" })).toBeDisabled();
  });

  it("lets the Owner pick the YouTrack project of a platform alert", async () => {
    const platform: Alert = {
      ...ci,
      id: "R1",
      projectId: undefined,
      projectName: undefined,
      kind: "runner_unreachable",
      subject: "r1",
    };
    let posted: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json([platform])),
      http.get("/api/alerts/R1/analysis-task", () =>
        json({
          ...preview,
          targets: [
            { projectId: "p1", projectName: "Alpha", youtrackProject: "SHOP" },
            { projectId: "p2", projectName: "Beta", youtrackProject: "OPS" },
          ],
        }),
      ),
      http.post("/api/alerts/R1/analysis-task", async ({ request }) => {
        posted = await request.json();
        return json(platform);
      }),
    );
    await renderApp("/alerts");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /^More actions/ }));
    await user.click(screen.getByRole("menuitem", { name: "Suggest analysis task" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.selectOptions(await within(dialog).findByRole("combobox", { name: "YouTrack project" }), "p2");
    await user.click(within(dialog).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(posted).toEqual({ language: "en", projectId: "p2" }));
  });

  it("shows a refused request and offers to suggest it again", async () => {
    const failed: Alert = {
      ...ci,
      analysisTask: { projectId: "p1", youtrackProject: "SHOP", requestedAt: ci.lastSeenAt, createdAt: null, attempt: 1,
        failure: "project_not_found", failedAt: ci.lastSeenAt },
    };
    server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/alerts", () => json([failed])));
    await renderApp("/alerts");
    const row = (await screen.findByText(fullText("CI failed on acme/app dev (checks failed)"))).closest("tr")!;
    expect(within(row).getByText(/YouTrack refused the analysis task \(SHOP: project not found\)/)).toBeInTheDocument();
    await userEvent.setup().click(within(row).getByRole("button", { name: /^More actions/ }));
    expect(screen.getByRole("menuitem", { name: "Suggest analysis task" })).toBeInTheDocument();
  });
});

describe("a failed re-read of the draft (KIN-574)", () => {
  const open = async () => {
    let status = 200;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () => json([ci])),
      http.get("/api/alerts/C1/analysis-task", () => (status === 200 ? json(preview) : apiError(status, status === 500 ? "internal" : "forbidden"))),
    );
    const { client } = await renderApp("/alerts");
    const user = userEvent.setup();
    const row = (await screen.findByText(fullText("CI failed on acme/app dev (checks failed)"))).closest("tr")!;
    await user.click(within(row).getByRole("button", { name: /^More actions/ }));
    await user.click(screen.getByRole("menuitem", { name: "Suggest analysis task" }));
    const dialog = await screen.findByRole("alertdialog");
    await within(dialog).findByText(preview.summary);
    return async (next: number) => {
      status = next;
      await act(() => client.invalidateQueries({ queryKey: ["alerts"] }));
      await act(() => client.refetchQueries({ type: "active" }));
      return dialog;
    };
  };

  it("keeps the draft and the button, and says in the dialog that it may be out of date", async () => {
    const fail = await open();
    const dialog = await fail(500);
    expect(await within(dialog).findByText("This may be out of date")).toBeInTheDocument();
    expect(within(dialog).getByText(preview.summary)).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Create task" })).toBeEnabled();
  });

  it("takes the draft away when the server refuses it", async () => {
    const fail = await open();
    const dialog = await fail(403);
    await waitFor(() => expect(within(dialog).queryByText(preview.summary)).not.toBeInTheDocument());
    expect(within(dialog).getByRole("alert")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Create task" })).toBeDisabled();
  });
});
