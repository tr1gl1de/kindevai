// KIN-581: whether there is a network is what requests say, not the browser.
import { onlineManager } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import { json, server } from "../test/msw";
import { api } from "./client";
import { checkConnection, isOffline, onConnection } from "./connection";

const health = (up: () => boolean) => http.get("/api/health", () => (up() ? json({ status: "ok", version: "t" }) : HttpResponse.error()));
const visibility = (v: string) => vi.spyOn(document, "visibilityState", "get").mockReturnValue(v as DocumentVisibilityState);

describe("the connection (KIN-581)", () => {
  afterEach(() => vi.restoreAllMocks());

  it("is not lost by the browser's word alone, nor by one request that failed", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.error()));
    window.dispatchEvent(new Event("offline"));
    await checkConnection();
    expect(isOffline()).toBe(false);
    await expect(api("GET", "/api/projects")).rejects.toMatchObject({ code: "network" });
    expect(isOffline()).toBe(false);
  });

  it("is lost when a request and the probe fail, though the browser says it is online, and back with any answer", async () => {
    let up = false;
    server.use(health(() => up), http.get("/api/projects", () => (up ? json([]) : HttpResponse.error())));
    expect(navigator.onLine).toBe(true);
    const heard = vi.fn<() => void>();
    const off = onConnection(heard);
    await expect(api("GET", "/api/projects")).rejects.toMatchObject({ code: "network" });
    expect(isOffline()).toBe(true);
    expect(onlineManager.isOnline()).toBe(false);
    up = true;
    await api("GET", "/api/projects");
    expect(isOffline()).toBe(false);
    expect(onlineManager.isOnline()).toBe(true);
    expect(heard).toHaveBeenCalledTimes(2);
    off();
  });

  it("is not there while something else answers for the server: a Wi-Fi's sign-in page, a proxy", async () => {
    const page = () => new Response("<html>Sign in to the Wi-Fi</html>", { headers: { "Content-Type": "text/html" } });
    let answer: () => Response = page;
    server.use(http.get("/api/health", () => answer()), http.get("/api/projects", () => answer()));
    await expect(api("GET", "/api/projects")).rejects.toMatchObject({ status: 0, code: "network" });
    expect(isOffline()).toBe(true);
    answer = () => new Response("Bad gateway", { status: 502 });
    await expect(api("GET", "/api/projects")).rejects.toMatchObject({ status: 502 });
    expect(await checkConnection()).toBe(false);
    answer = () => json({ status: "ok", version: "t" });
    expect(await checkConnection()).toBe(true);
    expect(isOffline()).toBe(false);
  });

  it("is doubted by a gateway's error, not by the server's own refusal", async () => {
    let own = true;
    server.use(health(() => false), http.get("/api/projects", () => (own ? json({ error: "maintenance" }, 503) : new Response("", { status: 504 }))));
    await expect(api("GET", "/api/projects")).rejects.toMatchObject({ code: "maintenance" });
    await new Promise((r) => setTimeout(r, 50));
    expect(isOffline()).toBe(false);
    own = false;
    await expect(api("GET", "/api/projects")).rejects.toMatchObject({ status: 504 });
    await vi.waitFor(() => expect(isOffline()).toBe(true));
  });

  it("takes an empty answer for what it is", async () => {
    server.use(http.post("/api/x", () => new Response(null, { status: 202 })), http.post("/api/y", () => new Response(null, { status: 204 })));
    await expect(api("POST", "/api/x")).resolves.toBeUndefined();
    await expect(api("POST", "/api/y")).resolves.toBeUndefined();
  });

  it("comes back by itself", async () => {
    let up = false;
    server.use(health(() => up));
    await checkConnection();
    expect(isOffline()).toBe(true);
    up = true;
    window.dispatchEvent(new Event("online"));
    await vi.waitFor(() => expect(isOffline()).toBe(false));
  });

  it("does not take a sleeping page's failure for offline, and tells who waits when it wakes", async () => {
    let up = false;
    server.use(health(() => up));
    const page = visibility("hidden");
    expect(await checkConnection()).toBe(false);
    expect(isOffline()).toBe(false);
    const heard = vi.fn<() => void>();
    const off = onConnection(heard);
    up = true;
    page.mockReturnValue("visible");
    document.dispatchEvent(new Event("visibilitychange"));
    await vi.waitFor(() => expect(heard).toHaveBeenCalledTimes(1));
    off();
  });
});
