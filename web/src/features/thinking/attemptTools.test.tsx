// KIN-497: the tool calls of a running attempt, followed while it runs (task talk, plan chat).
import { screen, waitFor } from "@testing-library/react";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ToolCalls } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { AttemptToolCalls, MAX_TOOLS_BACKOFF_MS, TOOLS_POLL_MS, toolsDelay } from "./AttemptTools";

const PATH = "/api/tasks/t1/steps/s1/attempts/2/tools";
const at = "2026-12-17T09:00:00Z";

function answers(...list: (ToolCalls | number)[]) {
  const asked: string[] = [];
  server.use(http.get(PATH, ({ request }) => {
    const a = list[Math.min(asked.length, list.length - 1)]!;
    asked.push(new URL(request.url).pathname);
    return typeof a === "number" ? apiError(a, a === 404 ? "not_found" : "internal") : json(a);
  }));
  return asked;
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  return () => vi.useRealTimers();
});

describe("AttemptToolCalls", () => {
  it("follows the running attempt's calls and shows the newest read", async () => {
    const asked = answers({ calls: [{ tool: "Bash", summary: "make test", status: "running", at }] },
      { calls: [{ tool: "Bash", summary: "make test", status: "done", at, durationMs: 4000 }] });
    const { container } = await renderWithI18n(<AttemptToolCalls taskId="t1" stepId="s1" fence={2} live />);
    expect(await screen.findByRole("button", { name: /Bash.*In progress.*make test/ })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(TOOLS_POLL_MS);
    expect(await screen.findByRole("button", { name: /Bash.*Done.*4 sec/ })).toBeInTheDocument();
    expect(asked.length).toBeGreaterThanOrEqual(2);
    await expectAccessible(container);
  });

  it("stops when the reader may no longer see the attempt, and asks nothing for an ended one", async () => {
    const asked = answers(404);
    const { container, unmount } = await renderWithI18n(<AttemptToolCalls taskId="t1" stepId="s1" fence={2} live />);
    await waitFor(() => expect(asked).toHaveLength(1));
    await vi.advanceTimersByTimeAsync(3 * TOOLS_POLL_MS);
    expect(asked).toHaveLength(1);
    expect(container).toBeEmptyDOMElement();
    unmount();
    const none = answers({ calls: [] });
    await renderWithI18n(<AttemptToolCalls taskId="t1" stepId="s1" fence={2} live={false} />);
    await vi.advanceTimersByTimeAsync(2 * TOOLS_POLL_MS);
    expect(none).toHaveLength(0);
  });

  it("backs off after failed reads, doubling up to a bound, and goes on at the usual pace once a read works (review)", async () => {
    const asked = answers(500, 500, { calls: [{ tool: "Bash", summary: "ls", status: "running", at }] });
    await renderWithI18n(<AttemptToolCalls taskId="t1" stepId="s1" fence={2} live />);
    await waitFor(() => expect(asked).toHaveLength(1));
    await vi.advanceTimersByTimeAsync(TOOLS_POLL_MS);
    expect(asked).toHaveLength(1); // not at the usual pace after a failure
    await vi.advanceTimersByTimeAsync(TOOLS_POLL_MS);
    await waitFor(() => expect(asked).toHaveLength(2));
    await vi.advanceTimersByTimeAsync(3 * TOOLS_POLL_MS);
    expect(asked).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(TOOLS_POLL_MS);
    await waitFor(() => expect(asked).toHaveLength(3));
    expect(await screen.findByRole("button", { name: /Bash/ })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(TOOLS_POLL_MS);
    await waitFor(() => expect(asked).toHaveLength(4));
  });

  it("toolsDelay: the usual pace, doubling after failures up to the bound or Retry-After", () => {
    expect(toolsDelay(0)).toBe(TOOLS_POLL_MS);
    expect(toolsDelay(1)).toBe(2 * TOOLS_POLL_MS);
    expect(toolsDelay(2)).toBe(4 * TOOLS_POLL_MS);
    expect(toolsDelay(20)).toBe(MAX_TOOLS_BACKOFF_MS);
    expect(toolsDelay(1, 9)).toBe(9000);
  });
});
