import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import { server } from "../test/msw";
import { ApiError, api } from "./client";

describe("api", () => {
  it("returns JSON and sends JSON bodies", async () => {
    server.use(http.post("/api/echo", async ({ request }) => HttpResponse.json({ got: await request.json(), ct: request.headers.get("content-type") })));
    await expect(api("POST", "/api/echo", { a: 1 })).resolves.toEqual({ got: { a: 1 }, ct: "application/json" });
  });

  it("maps error bodies to ApiError with code and field", async () => {
    server.use(http.post("/api/x", () => HttpResponse.json({ error: "validation", message: "m", field: "slug" }, { status: 422 })));
    await expect(api("POST", "/api/x", {})).rejects.toMatchObject({ status: 422, code: "validation", field: "slug" });
  });

  it("handles 204 and non-JSON errors", async () => {
    server.use(
      http.delete("/api/x", () => new HttpResponse(null, { status: 204 })),
      http.get("/api/x", () => new HttpResponse("<html>bad gateway</html>", { status: 502 })),
    );
    await expect(api("DELETE", "/api/x")).resolves.toBeUndefined();
    await expect(api("GET", "/api/x")).rejects.toMatchObject({ status: 502, code: "unknown" });
  });

  it("reports network failures as status 0", async () => {
    server.use(http.get("/api/down", () => HttpResponse.error()));
    await expect(api("GET", "/api/down")).rejects.toMatchObject({ status: 0, code: "network" });
  });

  it("passes a Retry-After header on as retryAfterSec unless the body names it (KIN-143)", async () => {
    server.use(
      http.post("/a", () => new Response(JSON.stringify({ error: "refresh_too_soon" }), { status: 429, headers: { "Retry-After": "125" } })),
      http.post("/b", () => new Response(JSON.stringify({ error: "limit", retryAfterSec: 7 }), { status: 429, headers: { "Retry-After": "125" } })),
      http.post("/c", () => new Response(JSON.stringify({ error: "x" }), { status: 503, headers: { "Retry-After": "Wed, 21 Oct 2026 07:28:00 GMT" } })),
    );
    await expect(api("POST", "/a")).rejects.toMatchObject({ status: 429, code: "refresh_too_soon", body: { retryAfterSec: 125 } });
    await expect(api("POST", "/b")).rejects.toMatchObject({ body: { retryAfterSec: 7 } });
    const err = await api("POST", "/c").catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect((err as ApiError).body?.retryAfterSec).toBeUndefined();
  });
});
