import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { en } from "../../i18n/locales/en";
import { ru } from "../../i18n/locales/ru";
import { RUNNER_AVAILABILITY, WAIT_REASONS } from "../queues/model";
import { BLOCKER_ACTIONS, BLOCKER_KINDS, BLOCKER_WHO } from "./model";

// KIN-247 (acceptance criterion): every code the blockers and agent queues APIs can send has a label in both
// languages. The codes are read from the Go sources, so a kind, action or wait reason added there fails here first.

// A string path, not new URL(): jsdom replaces the URL global, which fileURLToPath rejects.
const internalDir = join(dirname(fileURLToPath(import.meta.url)), "../../../../internal");

/** Values of the Go constants matching re (group 1) in the non-test files of the packages. */
function goCodes(dirs: string[], re: RegExp): string[] {
  const out = new Set<string>();
  for (const dir of dirs) {
    for (const f of readdirSync(join(internalDir, dir))) {
      if (!f.endsWith(".go") || f.endsWith("_test.go")) continue;
      for (const m of readFileSync(join(internalDir, dir, f), "utf8").matchAll(re)) out.add(m[1]!);
    }
  }
  return [...out].sort();
}

const apps = ["workflow/app", "tracker/app"];
const kinds = goCodes(apps, /\bBlocker[A-Z]\w*\s+BlockerKind\s*=\s*"([a-z_]+)"/g);
const actions = goCodes(["tracker/app"], /\bAction[A-Z]\w*\s+BlockerAction\s*=\s*"([a-z_]+)"/g);
const who = goCodes(["tracker/app"], /\bWho[A-Z]\w*\s*=\s*"([a-z_]+)"/g);
const waits = goCodes(["workflow/app"], /\bWait[A-Z]\w*\s+QueueWait\s*=\s*"([a-z_]+)"/g);
const availability = goCodes(["workflow/app"], /\bRunner[A-Z]\w*\s+RunnerAvailability\s*=\s*"([a-z_]+)"/g);
const phases = goCodes(["workflow/domain"], /\bQueuePhase[A-Z]\w*\s*=\s*"([a-z_]+)"/g);

const sorted = (xs: readonly string[]) => [...xs].sort();

// The codes of a failed SDK install come with the Control Plane's part of the same task, which lands on its own: a
// checkout without it has one kind and one action fewer, and the panel is that much ahead.
const ahead = kinds.includes("sdk_install_failed") ? [] : ["sdk_install_failed", "fix_sdk_install"];
const n = ahead.length ? 1 : 0;
const inGo = (xs: readonly string[]) => sorted(xs.filter((x) => !ahead.includes(x)));

describe("blocker and queue codes", () => {
  it("reads the codes of the Go code", () => {
    expect([kinds.length, actions.length, who.length, waits.length, availability.length, phases.length]).toEqual([25 - n, 22 - n, 7, 20, 5, 4]);
  });

  it("knows every code of the API", () => {
    expect(inGo(BLOCKER_KINDS)).toEqual(kinds);
    expect(inGo(BLOCKER_ACTIONS)).toEqual(actions);
    expect(sorted(BLOCKER_WHO)).toEqual(who);
    expect(sorted(WAIT_REASONS)).toEqual(waits);
    expect(sorted(RUNNER_AVAILABILITY)).toEqual(availability);
  });

  it.each([
    ["en", en],
    ["ru", ru],
  ])("labels every code in %s", (_lng, c) => {
    const blockers = c.blockers as Record<string, string>;
    const queues = c.queues as Record<string, string>;
    const keys = [
      ...kinds.map((k) => `kind_${k}`),
      ...actions.map((a) => `action_${a}`),
      ...who.map((w) => `who_${w}`),
      // A user is named by their login.
      ...who.filter((w) => w !== "user").map((w) => `whoIs_${w}`),
    ];
    expect(keys.filter((k) => !blockers[k])).toEqual([]);
    const queueKeys = [...waits.map((w) => `wait_${w}`), ...availability.map((a) => `availability_${a}`), ...phases.map((p) => `phase_${p}`)];
    expect(queueKeys.filter((k) => !queues[k])).toEqual([]);
  });
});
