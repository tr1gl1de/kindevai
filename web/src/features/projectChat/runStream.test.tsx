// KIN-539: the project chat follows the orchestrator run's steps from the live endpoint, by cursor.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { http } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { OrchestratorLive } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, server } from "../../test/msw";
import { gatherRun } from "./api";
import { ProjectChat } from "./ProjectChat";

const call = (id: string, tool: string, status = "done") => ({ id, tool, status, at: "2026-12-18T10:00:00Z" }) as never;
const live = (over: Partial<OrchestratorLive>): OrchestratorLive => ({ running: true, toolsNext: 0, ...over });

describe("gatherRun (KIN-539)", () => {
  it("merges a call by id and keeps the cursor of the read", () => {
    const a = gatherRun(undefined, live({ runId: "r1", state: "running", tools: { calls: [call("c1", "Read", "running")] }, toolsNext: 3 }));
    const b = gatherRun(a, live({ runId: "r1", state: "running", tools: { calls: [call("c1", "Read"), call("c2", "Grep")] }, toolsNext: 9, toolsCapped: true }));
    expect(b.tools?.calls.map((c) => c.id)).toEqual(["c1", "c2"]);
    expect(b.tools?.calls[0]?.status).toBe("done");
    expect(b.toolsAfter).toBe(9);
    expect(b.capped).toBe(true);
  });

  it("starts a different run from nothing", () => {
    const a = gatherRun(undefined, live({ runId: "r1", tools: { calls: [call("c1", "Read")] }, toolsNext: 3 }));
    const b = gatherRun(a, live({ runId: "r2", tools: { calls: [call("d1", "Grep")] }, toolsNext: 1 }));
    expect(b.tools?.calls.map((c) => c.id)).toEqual(["d1"]);
  });
});

describe("project chat stream (KIN-539)", () => {
  it("shows the run's steps from the live endpoint, asking after the cursor", async () => {
    const asked: (string | null)[] = [];
    server.use(
      http.get("/api/projects/p1/orchestrator/messages", () => json({ messages: [], nextBefore: 0 })),
      http.get("/api/projects/p1/orchestrator/actions", () => json({ actions: [], nextBefore: 0 })),
      http.get("/api/projects/p1/orchestrator/live", ({ request }) => {
        asked.push(new URL(request.url).searchParams.get("toolsAfter"));
        return json(live({ runId: "r1", state: "running", tools: { calls: [call("c1", "Read"), call("c2", "Grep")] }, toolsNext: 5 }));
      }),
    );
    const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
    const i18n = await createI18n({ lng: "en" });
    await loadFullCatalogue(i18n);
    render(
      <QueryClientProvider client={client}>
        <I18nextProvider i18n={i18n}>
          <MemoryRouter>
            <ProjectChat projectId="p1" userId="u1" />
          </MemoryRouter>
        </I18nextProvider>
      </QueryClientProvider>,
    );
    expect(await screen.findByText(/2 steps/i)).toBeInTheDocument();
    expect(asked[0]).toBe("0");
  });
});
