import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Attempt } from "../../api/types";
import { renderWithI18n } from "../../test/render";
import { AttemptRow } from "./AttemptRow";

const attempt = (over: Partial<Attempt>): Attempt => ({
  number: 1, runnerId: "r1", fence: 1, state: "RUNNING", startedAt: "2026-12-18T10:00:00Z", finishedAt: null,
  workStartedAt: null, workEndedAt: null, workStatus: "running", workMs: 0, ...over,
} as Attempt);

describe("an interrupted attempt (KIN-532)", () => {
  it("says it stops at a safe point, in neutral words, not as an error", async () => {
    const { container } = await renderWithI18n(
      <AttemptRow taskId="t1" stepId="s1" a={attempt({ interruptPending: true })} isOwner />,
    );
    expect(screen.getByRole("status")).toHaveTextContent("Stopping at a safe point");
    expect(container.querySelector(".field-error")).toBeNull();
  });

  it("says in Russian too", async () => {
    await renderWithI18n(<AttemptRow taskId="t1" stepId="s1" a={attempt({ interruptPending: true })} isOwner />, "ru");
    expect(screen.getByRole("status")).toHaveTextContent("Останавливается в безопасной точке");
  });

  it("an attempt that ended at the interrupt is no failure", async () => {
    const { container } = await renderWithI18n(
      <AttemptRow taskId="t1" stepId="s1" a={attempt({ state: "CANCELLED", interrupted: true, finishedAt: "2026-12-18T10:01:00Z" })} isOwner />,
    );
    expect(screen.getByText(/Interrupted by you/)).toBeInTheDocument();
    expect(container.querySelector(".field-error")).toBeNull();
  });
});
