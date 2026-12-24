import { QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { http } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { createQueryClient } from "../../app/queryClient";
import { json, server } from "../../test/msw";
import { useProvisioningJob } from "./api";

/** The events stream the browser gave up on: closed, and no reconnect (a proxy's answer, a 5xx). */
class Stream {
  static readonly CLOSED = 2;
  static opened: Stream[] = [];
  readyState = 1;
  onerror: ((e: Event) => void) | null = null;
  constructor() {
    Stream.opened.push(this);
  }
  addEventListener() {}
  close() {
    this.readyState = Stream.CLOSED;
  }
  fail(readyState: number) {
    this.readyState = readyState;
    this.onerror?.(new Event("error"));
  }
}

describe("useProvisioningJob (KIN-635)", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    Stream.opened = [];
  });

  it("polls often again once the events stream is closed for good", async () => {
    vi.stubGlobal("EventSource", Stream);
    let reads = 0;
    server.use(http.get("/api/provisioning/jobs/j1", () => {
      reads++;
      return json({ id: "j1", status: "running" });
    }));
    const client = createQueryClient({ defaultOptions: { queries: { retry: false } } });
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
    const { unmount } = renderHook(() => useProvisioningJob("j1", 20), { wrapper });
    await waitFor(() => expect(reads).toBe(1));
    act(() => Stream.opened[0]!.fail(Stream.CLOSED));
    // The stream's own pace is 10 s: more reads within the wait come from the fallback poll.
    await waitFor(() => expect(reads).toBeGreaterThan(2));
    unmount();
    client.clear();
  });
});
