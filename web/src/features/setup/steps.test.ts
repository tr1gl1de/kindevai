import { describe, expect, it } from "vitest";
import { deriveSteps, doneCount, firstIncomplete, nextAfter, stepFromQuery, stepStatus, type SetupFacts } from "./steps";

const none: SetupFacts = {
  projects: 0, githubApp: false, hasRepository: false, runnersApproved: 0, telegramConfigured: false, telegramLinked: false,
};

describe("setup step derivation", () => {
  it("marks nothing done on a fresh installation and starts at the project", () => {
    const steps = deriveSteps(none);
    expect(steps.map((s) => s.id)).toEqual(["project", "repository", "runner", "telegram"]);
    expect(steps.every((s) => !s.done)).toBe(true);
    expect(firstIncomplete(steps)).toBe(0);
    expect(doneCount(steps)).toBe(0);
  });

  it.each<[string, Partial<SetupFacts>, boolean[]]>([
    ["a project", { projects: 1 }, [true, false, false, false]],
    ["a repository without the GitHub App", { projects: 1, hasRepository: true }, [true, false, false, false]],
    ["the GitHub App without a repository", { projects: 1, githubApp: true }, [true, false, false, false]],
    ["the GitHub App and a repository", { projects: 1, githubApp: true, hasRepository: true }, [true, true, false, false]],
    ["an approved runner", { runnersApproved: 1 }, [false, false, true, false]],
    ["a bot that is not linked", { telegramConfigured: true }, [false, false, false, false]],
    ["a link without a bot", { telegramLinked: true }, [false, false, false, false]],
    ["a bot and a linked account", { telegramConfigured: true, telegramLinked: true }, [false, false, false, true]],
  ])("computes done from the real state: %s", (_name, facts, done) => {
    expect(deriveSteps({ ...none, ...facts }).map((s) => s.done)).toEqual(done);
  });

  it("resumes at the first incomplete step and counts done steps", () => {
    const steps = deriveSteps({ ...none, projects: 2, runnersApproved: 1 });
    expect(firstIncomplete(steps)).toBe(1);
    expect(doneCount(steps)).toBe(2);
    const all = deriveSteps({ projects: 1, githubApp: true, hasRepository: true, runnersApproved: 1, telegramConfigured: true, telegramLinked: true });
    expect(firstIncomplete(all)).toBe(-1);
    expect(doneCount(all)).toBe(4);
  });

  it("skips to the next incomplete step, wrapping around, or finishes", () => {
    const steps = deriveSteps({ ...none, hasRepository: false, runnersApproved: 1 });
    expect(nextAfter(steps, 0)).toBe(1);
    expect(nextAfter(steps, 1)).toBe(3); // the runner step is already done
    expect(nextAfter(steps, 3)).toBe(0); // wraps to what is still open
    const onlyLast = deriveSteps({ projects: 1, githubApp: true, hasRepository: true, runnersApproved: 1, telegramConfigured: false, telegramLinked: false });
    expect(nextAfter(onlyLast, 3)).toBe(-1); // nothing else is open
  });

  it("shows done, skipped (left without finishing) or to do", () => {
    const steps = deriveSteps({ ...none, projects: 1 });
    const visited = new Set([0, 1]);
    expect(stepStatus(steps, 0, 2, visited)).toBe("done");
    expect(stepStatus(steps, 1, 2, visited)).toBe("skipped");
    expect(stepStatus(steps, 2, 2, visited)).toBe("current");
    expect(stepStatus(steps, 3, 2, visited)).toBe("todo");
  });
});

describe("stepFromQuery (KIN-162)", () => {
  it("maps a step id from /setup?step= to its index and ignores anything else", () => {
    expect(stepFromQuery("project")).toBe(0);
    expect(stepFromQuery("telegram")).toBe(3);
    expect(stepFromQuery("nope")).toBeNull();
    expect(stepFromQuery(null)).toBeNull();
  });
});
