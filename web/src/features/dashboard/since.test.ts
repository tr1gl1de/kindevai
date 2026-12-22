import { beforeEach, describe, expect, it } from "vitest";
import { arrive, looked, readVisit, VISIT_GAP_MS, VISIT_MAX_MS, writeVisit } from "./since";
import { newSince } from "./waiting";

const T = Date.parse("2026-12-07T09:00:00Z");
const MIN = 60_000;
const morning = "2026-12-07T09:00:00Z";

beforeEach(() => localStorage.clear());

describe("the person's last visit (KIN-584)", () => {
  it("has nothing to compare with on a first visit", () => {
    expect(arrive(undefined, T)).toEqual({ at: T, start: T });
  });

  it("keeps one visit, and its summary, through reloads and pauses under 30 minutes", () => {
    const v = { since: "2026-12-06T18:00:00Z", look: morning, at: T, start: T };
    expect(arrive(v, T + VISIT_GAP_MS)).toEqual({ ...v, at: T + VISIT_GAP_MS });
  });

  it("reads from what the previous visit showed after 30 minutes without activity", () => {
    const next = arrive({ since: "2026-12-06T18:00:00Z", look: morning, at: T, start: T }, T + VISIT_GAP_MS + MIN);
    expect(next).toEqual({ since: morning, at: T + VISIT_GAP_MS + MIN, start: T + VISIT_GAP_MS + MIN });
  });

  it("loses nothing after a visit that never showed the summary (a failed load, a background tab)", () => {
    expect(arrive({ since: "2026-12-06T18:00:00Z", at: T, start: T }, T + 60 * MIN).since).toBe("2026-12-06T18:00:00Z");
  });

  it("remembers the first showing of a visit, so what arrives while it lasts is shown again next time", () => {
    const first = looked({ at: T, start: T }, morning);
    expect(first.look).toBe(morning);
    expect(looked(first, "2026-12-07T09:20:00Z").look).toBe(morning);
  });

  it("ends a visit after four hours, however often the person looks", () => {
    let v = looked(arrive(undefined, T), morning);
    let t = T;
    while (t - T <= VISIT_MAX_MS) {
      t += 20 * MIN;
      v = arrive(v, t);
    }
    expect(v).toEqual({ since: morning, at: t, start: t });
  });

  it("is kept per person", () => {
    writeVisit("u1", { at: T, start: T, look: morning });
    expect(readVisit("u1")).toEqual({ at: T, start: T, look: morning });
    expect(readVisit("u2")).toBeUndefined();
  });

  it("treats a broken record as a first visit", () => {
    for (const bad of ["{", "null", "7", '{"at":"x"}']) {
      localStorage.setItem("kindevai.visit.u1", bad);
      expect(readVisit("u1")).toBeUndefined();
    }
  });

  it("calls new what started to wait after the last visit, never a connection that is checked again and again", () => {
    const item = (what: "failed" | "integration", since?: string) => ({ key: "k", what, since, href: "/" });
    expect(newSince(item("failed", "2026-12-07T10:00:00Z"), morning)).toBe(true);
    expect(newSince(item("failed", "2026-12-07T08:00:00Z"), morning)).toBe(false);
    expect(newSince(item("failed", "2026-12-07T10:00:00Z"), undefined)).toBe(false);
    expect(newSince(item("integration", "2026-12-07T10:00:00Z"), morning)).toBe(false);
  });
});
