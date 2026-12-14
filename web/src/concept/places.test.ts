// @vitest-environment node
// KIN-373: no screen is lost on the way to the new shell: every address of the app has its place in both variants.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { groupOf, saying, TASKS, WAITING } from "./model";
import { placeOf, PLACES } from "./places";

const app = readFileSync(fileURLToPath(new URL("../app/App.tsx", import.meta.url)), "utf8");
const addresses = [...new Set([...app.matchAll(/path="\/([^/"]*)/g)].map((m) => m[1]!))];

describe("places of the concept", () => {
  it("has a place in both variants for every address of the app, and no other", () => {
    expect(addresses.length).toBeGreaterThan(20);
    expect(PLACES.map((p) => p.address).sort()).toEqual(addresses.sort());
    expect(PLACES.filter((p) => !p.a || !p.b || !p.holds)).toEqual([]);
  });

  it("opens a deep address at its place", () => {
    expect(placeOf("/machines/ABC/policy")?.name).toBe("Машины");
    expect(placeOf("/nowhere")).toBeUndefined();
  });

  it("says in words what every task is doing, and counts those that wait as the app does", () => {
    expect(TASKS.filter((t) => /^$|undefined/.test(saying(t)))).toEqual([]);
    expect(TASKS.filter((t) => groupOf(t) === "you")).toHaveLength(8);
    expect(WAITING).toBe(10); // the demo's "Ждут вас"
  });
});
