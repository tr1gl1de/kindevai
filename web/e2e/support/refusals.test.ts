import { PlannedRefusal } from "./refusals";

// KIN-456: a screen may answer its write with a refusal on purpose (403 step_up_required opens the prompt). Only that
// one answer, served once by the suite's route handler, is not a console error.

describe("PlannedRefusal", () => {
  const write = { method: "DELETE", path: "/api/auth/sessions/s2", status: 403, json: {} };

  it("excuses the planned refusal once, after the route handler served it", () => {
    const r = new PlannedRefusal({ write, expectRefusal: true });
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(false); // not served yet
    r.served("DELETE", 403, "/api/auth/sessions/s2");
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(true);
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(false); // one occurrence only
  });

  it("does not excuse a second refusal the handler served", () => {
    const r = new PlannedRefusal({ write, expectRefusal: true });
    r.served("DELETE", 403, "/api/auth/sessions/s2");
    r.served("DELETE", 403, "/api/auth/sessions/s2");
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(true);
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(false);
  });

  it("matches method, status and path exactly", () => {
    const r = new PlannedRefusal({ write, expectRefusal: true });
    r.served("DELETE", 403, "/api/auth/sessions/s2");
    expect(r.excuses("POST", 403, "/api/auth/sessions/s2")).toBe(false);
    expect(r.excuses("DELETE", 401, "/api/auth/sessions/s2")).toBe(false);
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s3")).toBe(false);
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(true);
  });

  it("excuses nothing unless the screen says it expects the refusal", () => {
    const r = new PlannedRefusal({ write });
    r.served("DELETE", 403, "/api/auth/sessions/s2");
    expect(r.excuses("DELETE", 403, "/api/auth/sessions/s2")).toBe(false);
  });

  it("excuses nothing a screen without a write gets", () => {
    const r = new PlannedRefusal({});
    r.served("GET", 500, "/api/overview");
    expect(r.excuses("GET", 500, "/api/overview")).toBe(false);
  });
});
