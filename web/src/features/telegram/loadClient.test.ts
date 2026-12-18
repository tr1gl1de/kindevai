import { describe, expect, it, vi } from "vitest";
import { loadClient } from "./loadClient";

const client = { applyThemeParams: () => {} } as unknown as typeof import("./client");
const memory = () => {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) } as unknown as Storage;
};

describe("loadClient (KIN-555)", () => {
  it("returns the chunk", async () => {
    expect(await loadClient(() => Promise.resolve(client), vi.fn<() => void>(), memory())).toBe(client);
  });
  it("retries once", async () => {
    const load = vi.fn<() => Promise<typeof import("./client")>>().mockRejectedValueOnce(new Error("net")).mockResolvedValueOnce(client);
    expect(await loadClient(load, vi.fn<() => void>(), memory())).toBe(client);
    expect(load).toHaveBeenCalledTimes(2);
  });
  it("reloads once when the chunk will not load, then falls back to the default theme", async () => {
    const store = memory();
    const reload = vi.fn<() => void>();
    const load = vi.fn<() => Promise<typeof import("./client")>>().mockRejectedValue(new Error("stale hash"));
    const pending = loadClient(load, reload, store);
    const settled = await Promise.race([pending.then(() => "settled"), new Promise((r) => setTimeout(() => r("waiting"), 20))]);
    expect(settled).toBe("waiting"); // the page is reloading
    expect(reload).toHaveBeenCalledTimes(1);
    expect(await loadClient(load, reload, store)).toBeNull(); // after the reload: no loop
    expect(reload).toHaveBeenCalledTimes(1);
  });
  it("clears the reload guard after a success", async () => {
    const store = memory();
    store.setItem("kindevai.tg-client-reloaded", "1");
    await loadClient(() => Promise.resolve(client), vi.fn<() => void>(), store);
    expect(store.getItem("kindevai.tg-client-reloaded")).toBeNull();
  });
});
