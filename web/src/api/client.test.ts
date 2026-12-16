import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";
import { server } from "../test/msw";
import { ApiError, api, isApiError, isStepUpCancelled, setStepUpHandler, type StepUpChallenge } from "./client";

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

describe("api step-up (KIN-442)", () => {
  const required = (scope: string, tier = "dangerous") =>
    HttpResponse.json({ error: "step_up_required", message: "confirm this action first", scope, tier, family: scope.split(":")[0], methods: ["passkey", "password"] }, { status: 403 });

  it("asks once and sends the original request again after a grant", async () => {
    let posts = 0;
    const bodies: unknown[] = [];
    server.use(
      http.post("/api/runners/enrollment-tokens", async ({ request }) => {
        posts++;
        bodies.push(await request.json());
        return posts === 1 ? required("enrollment_token:create") : HttpResponse.json({ token: "t" }, { status: 201 });
      }),
    );
    const asked: StepUpChallenge[] = [];
    const off = setStepUpHandler(async (c) => {
      asked.push(c);
      return true;
    });
    try {
      await expect(api("POST", "/api/runners/enrollment-tokens", { name: "a" })).resolves.toEqual({ token: "t" });
    } finally {
      off();
    }
    expect(posts).toBe(2);
    expect(bodies).toEqual([{ name: "a" }, { name: "a" }]);
    expect(asked).toEqual([{ scope: "enrollment_token:create", tier: "dangerous", family: "enrollment_token", methods: ["passkey", "password"] }]);
  });

  it("rejects with step_up_cancelled and does not resend when the prompt is cancelled", async () => {
    let posts = 0;
    server.use(http.post("/api/x", () => (posts++, required("runner_revoke:r1"))));
    const off = setStepUpHandler(async () => false);
    try {
      const err = await api("POST", "/api/x").catch((e: unknown) => e);
      expect(isApiError(err, "step_up_cancelled")).toBe(true);
      expect(isStepUpCancelled(err)).toBe(true);
    } finally {
      off();
    }
    expect(posts).toBe(1);
  });

  it("never sends a request a third time: a second 403 after the grant is an error, not another prompt", async () => {
    let posts = 0;
    let asked = 0;
    server.use(http.post("/api/x", () => (posts++, required("runner_revoke:r1"))));
    const off = setStepUpHandler(async () => (asked++, true));
    try {
      await expect(api("POST", "/api/x")).rejects.toMatchObject({ status: 403, code: "step_up_required" });
    } finally {
      off();
    }
    expect(posts).toBe(2);
    expect(asked).toBe(1);
  });

  it("does not prompt for a request the server already allows (a sensitive family window)", async () => {
    let asked = 0;
    server.use(http.post("/api/approvals/a2/approve", () => HttpResponse.json({ ok: true })));
    const off = setStepUpHandler(async () => (asked++, true));
    try {
      await expect(api("POST", "/api/approvals/a2/approve", {})).resolves.toEqual({ ok: true });
    } finally {
      off();
    }
    expect(asked).toBe(0);
  });

  it("leaves the step-up endpoints and a request without a handler alone", async () => {
    let asked = 0;
    server.use(
      http.post("/api/auth/step-up", () => required("passkey:x")),
      http.post("/api/y", () => required("runner_revoke:r1")),
    );
    await expect(api("POST", "/api/y")).rejects.toMatchObject({ code: "step_up_required", body: { scope: "runner_revoke:r1" } });
    const off = setStepUpHandler(async () => (asked++, true));
    try {
      await expect(api("POST", "/api/auth/step-up", {})).rejects.toMatchObject({ code: "step_up_required" });
    } finally {
      off();
    }
    expect(asked).toBe(0);
  });

  it("does not prompt when the account has no way to confirm", async () => {
    let asked = 0;
    server.use(http.post("/api/x", () => HttpResponse.json({ error: "step_up_required", scope: "user_create:new", tier: "dangerous", methods: [] }, { status: 403 })));
    const off = setStepUpHandler(async () => (asked++, true));
    try {
      await expect(api("POST", "/api/x")).rejects.toMatchObject({ code: "step_up_required" });
    } finally {
      off();
    }
    expect(asked).toBe(0);
  });

  it("prompts when the answer does not list the methods: the prompt asks the server for them", async () => {
    const asked: StepUpChallenge[] = [];
    server.use(http.post("/api/x", () => HttpResponse.json({ error: "step_up_required", scope: "sessions:revoke", methods: null }, { status: 403 })));
    const off = setStepUpHandler(async (c) => (asked.push(c), false));
    try {
      await expect(api("POST", "/api/x")).rejects.toMatchObject({ code: "step_up_cancelled" });
    } finally {
      off();
    }
    expect(asked).toEqual([{ scope: "sessions:revoke", tier: "dangerous", family: "sessions", methods: undefined }]);
  });

  it("gives up when the caller aborts while the prompt is open", async () => {
    server.use(http.post("/api/x", () => required("runner_revoke:r1")));
    const ctl = new AbortController();
    const off = setStepUpHandler((_c, signal) => new Promise<boolean>((resolve) => signal?.addEventListener("abort", () => resolve(false))));
    try {
      const p = api("POST", "/api/x", undefined, ctl.signal);
      setTimeout(() => ctl.abort(), 10);
      await expect(p).rejects.toBeDefined();
    } finally {
      off();
    }
  });
});
