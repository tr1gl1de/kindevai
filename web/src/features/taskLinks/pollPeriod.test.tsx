// KIN-690: the task page reads its card once; the card's own page and the board keep their pace.
import { QueryClient, QueryClientProvider, type Query, type QueryObserverOptions } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { http } from "msw";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { json, server } from "../../test/msw";
import { BOARD_POLL_MS } from "../tracker/board/api";
import { useIssuePage } from "../tracker/issue/api";
import { useYouTrackIssue } from "../tracker/youtrack/api";

/** What the hook's one query would wait before asking again, once it has `data`. */
async function periodOf(hook: () => { data?: unknown }) {
  const client = new QueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const { result, unmount } = renderHook(hook, { wrapper });
  await waitFor(() => expect(result.current.data).toBeDefined());
  const query = client.getQueryCache().getAll()[0] as Query;
  const { refetchInterval } = query.observers[0]!.options as QueryObserverOptions;
  const period = typeof refetchInterval === "function" ? refetchInterval(query) : refetchInterval;
  unmount();
  return period;
}

const youtrack = (body: object) => server.use(http.get("/api/projects/p1/youtrack/issues/KIN-7", () => json(body)));

describe("how often a card is read", () => {
  it("is unchanged on the local card's page and off on the task page", async () => {
    server.use(http.get("/api/issues/PAY-3", () => json({ key: "PAY-3", links: [] })));
    expect(await periodOf(() => useIssuePage("PAY-3"))).toBe(5000);
    expect(await periodOf(() => useIssuePage("PAY-3", { every: false }))).toBe(false);
  });

  it.each([
    ["read", { loading: false, detail: { links: [] } }, BOARD_POLL_MS, false],
    ["not read yet", { loading: true, detail: null }, 1000, 1000],
    ["being read again", { loading: true, detail: { links: [] } }, 1000, false],
    ["not readable", { loading: false, detail: null, problem: "unreachable" }, BOARD_POLL_MS, false],
  ] as const)("is unchanged on the YouTrack issue's page, and only a first reading is waited for on the task page (%s)", async (_, body, page, task) => {
    youtrack(body);
    expect(await periodOf(() => useYouTrackIssue("p1", "KIN-7"))).toBe(page);
    expect(await periodOf(() => useYouTrackIssue("p1", "KIN-7", { every: false }))).toBe(task);
  });
});
