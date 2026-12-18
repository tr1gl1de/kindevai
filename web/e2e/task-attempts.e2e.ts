import { test } from "@playwright/test";

// KIN-564: the default (workbench) shell's task desk shows no attempts, logs, workspace or thinking, so the visual screens
// task-steps and task-thinking open the classic page (`?shell=classic`, which sticks in localStorage: see KIN-564).
// These cases are the gap, kept visible: when the desk shows attempts, drop the classic override in support/screens.ts
// and turn them into real checks. This gap blocks the dev -> main release.
test.fixme("TODO(KIN-564): task-steps on the default workbench shell shows the attempts", async () => {});
test.fixme("TODO(KIN-564): task-thinking on the default workbench shell shows what a running agent thinks", async () => {});
