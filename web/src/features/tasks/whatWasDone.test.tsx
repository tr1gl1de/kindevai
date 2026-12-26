import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Execution, PullRequest, Step, TaskDetail } from "../../api/types";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { WhatWasDone } from "./WhatWasDone";

const step = (over: Partial<Step> = {}): Step => ({
  id: "s1", key: "api", title: "API", repository: "acme/app", dependsOn: [], state: "SUCCEEDED", fence: 1, attempts: [],
  agentTime: { ms: 1000, status: "complete" }, report: "", ...over,
});

const detail = (steps: Step[], prs: PullRequest[] = []): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", state: "RUNNING", planRevision: 1,
    createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z" },
  revision: null, planning: null, canManage: true, canMergeWithoutCI: false, pullRequests: prs,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
  execution: { id: "e1", planRevision: 1, planHash: "h", state: "RUNNING", createdAt: "2026-12-15T10:00:00Z", finishedAt: null,
    steps, agentTime: { ms: 1000, status: "complete" }, summary: "" } as Execution,
} as TaskDetail);

const reviewed: Step["review"] = {
  phase: "publish", round: 0, maxRounds: 2,
  handoff: { attempt: 1, summary: "Added GET /x", docs: [], openQuestions: [], files: ["api/a.go", "api/b.go"], filesTotal: 2,
    testStatus: "passed", tests: null },
  verdict: { attempt: 2, round: 0, verdict: "approve", summary: "ok", findings: [] },
};

describe("WhatWasDone (KIN-390)", () => {
  it("shows each step's report in plain words with its files, tests, review and pull request", async () => {
    const pr: PullRequest = { repository: "acme/app", branch: "feature/t1--s1", headSha: "h", state: "open", number: 12,
      url: "https://github.com/acme/app/pull/12", current: true } as PullRequest;
    const { container } = await renderWithI18n(
      <WhatWasDone d={detail([step({ report: "Login now checks the e-mail.\nSecond line.", review: reviewed })], [pr])} />,
    );
    const s = screen.getByRole("region", { name: "What was done" });
    expect(within(s).getByText(/Login now checks the e-mail\./)).toBeInTheDocument();
    // No code: the names only folded under their count.
    const count = within(s).getByText("2 files");
    expect(count.closest("summary")).not.toBeNull();
    expect(within(count.closest("details")!).getByText("api/a.go")).toBeInTheDocument();
    expect(within(s).getByText("Passed")).toBeInTheDocument();
    expect(within(s).getByText("Approved")).toBeInTheDocument();
    expect(within(s).getByRole("link", { name: /Pull request #12/ })).toHaveAttribute("href", pr.url);
    await expectAccessible(container);
  });

  it("is folded while all went well, its row says how many steps are done; a failure opens it (KIN-684)", async () => {
    const { unmount } = await renderWithI18n(<WhatWasDone d={detail([step({ report: "x", review: reviewed }), step({ id: "s2", key: "web", title: "Web", state: "RUNNING" })])} />);
    const fold = () => screen.getByRole("heading", { level: 2, name: "What was done" }).closest("details")!;
    expect(fold()).not.toHaveAttribute("open");
    expect(fold().querySelector("summary")).toHaveTextContent("Steps done: 1 of 2");
    unmount();
    for (const over of [{ state: "FAILED" }, { review: { ...reviewed!, handoff: { ...reviewed!.handoff!, testStatus: "missing" } } }] as Partial<Step>[]) {
      const r = await renderWithI18n(<WhatWasDone d={detail([step({ report: "x", review: reviewed, ...over })])} />);
      expect(fold()).toHaveAttribute("open");
      r.unmount();
    }
    // Shut by the reader, its row still counts what went wrong.
    await renderWithI18n(<WhatWasDone d={detail([step({ state: "FAILED" }), step({ id: "s2", key: "web", title: "Web", state: "FAILED" }), step({ id: "s3", key: "db", title: "DB", review: reviewed })])} />);
    expect(fold().querySelector("summary")).toHaveTextContent("Steps done: 1 of 3, need attention: 2");
  });

  it("renders the agent's words as text, never as markup", async () => {
    await renderWithI18n(<WhatWasDone d={detail([step({ report: '<img src=x onerror="alert(1)"><a href="https://e">link</a>' })])} />);
    expect(document.querySelector("img")).toBeNull();
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getByText(/<img src=x/)).toBeInTheDocument();
  });

  it("says when the summary comes, and shows nothing before a run", async () => {
    await renderWithI18n(<WhatWasDone d={detail([step({ state: "RUNNING" }), step({ id: "s2", key: "web", title: "Web" })])} />, "ru");
    expect(screen.getByRole("region", { name: "Что сделано" })).toBeInTheDocument();
    expect(screen.getByText("Сводка появится, когда шаг закончится.")).toBeInTheDocument();
    expect(screen.getByText("Агент не оставил сводки.")).toBeInTheDocument();
    const { container } = await renderWithI18n(<WhatWasDone d={{ ...detail([]), execution: null }} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("says which attempt the tests are about when a later one failed the step (KIN-583)", async () => {
    const attempts = [{ number: 1 }, { number: 2 }, { number: 3 }] as Step["attempts"];
    await renderWithI18n(<WhatWasDone d={detail([step({ state: "FAILED", report: "x", attempts, review: reviewed })])} />);
    expect(screen.getByText("Tests (attempt 1)")).toBeInTheDocument();
    expect(screen.queryByText("Tests")).not.toBeInTheDocument();
  });

  it("counts the files the runner did not name", async () => {
    const files = ["a", "b", "c", "d", "e", "f", "g"];
    const r = { ...reviewed!, handoff: { ...reviewed!.handoff!, files, filesTotal: 9 } };
    await renderWithI18n(<WhatWasDone d={detail([step({ review: r, report: "x" })])} />);
    expect(screen.getByText("9 files")).toBeInTheDocument();
    expect(screen.getByText("…and 2 more")).toBeInTheDocument();
  });
});
