// KIN-120: a state badge carries its tone three ways — text, an icon and a colour — never colour alone.
import { screen } from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { describe, expect, it } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { renderWithI18n } from "../test/render";
import { PriorityBadge } from "../features/queues/PriorityBadge";
import { Icon } from "./Icon";
import { blockedIcon, inboxIcon, priorityCriticalIcon } from "./icons";
import { Badge } from "./Badge";
import { AttemptStateBadge, StepStateBadge, TaskStateBadge } from "../features/tasks/badges";
import type { TaskState } from "../api/types";
import { AvailabilityBadge } from "../features/runners/AvailabilityBadge";
import { StatusBadge } from "../features/runners/StatusBadge";
import { StateBadge } from "../features/approvals/badges";

/** A task's badge reads who is signed in: only the Owner is told "Waiting for you". */
function asOwner(ui: ReactElement) {
  const client = createQueryClient();
  client.setQueryData(["me"], { id: "u1", login: "owner", role: "owner" });
  return <QueryClientProvider client={client}>{ui}</QueryClientProvider>;
}

const icon = (badge: HTMLElement) => badge.querySelector("svg.badge-icon");

describe("Badge", () => {
  it.each(["info", "success", "warning", "danger"] as const)("shows a decorative icon with the %s tone", async (tone) => {
    await renderWithI18n(<Badge tone={tone}>State</Badge>);
    const badge = screen.getByText("State");
    expect(badge).toHaveClass("badge", `tone-${tone}`);
    expect(icon(badge)).toHaveAttribute("aria-hidden", "true");
    expect(icon(badge)).toHaveAttribute("data-tone", tone);
  });

  it("shows text only for a neutral state", async () => {
    await renderWithI18n(<Badge>Queued</Badge>);
    const badge = screen.getByText("Queued");
    expect(badge).toHaveClass("badge", "tone-neutral");
    expect(icon(badge)).toBeNull();
  });
});

// The visual mapping of Brand System components.md: preparing → neutral, in progress → info, waiting for a person →
// warning, succeeded → success, failed → danger, cancelled → neutral, offline → neutral/warning with its own label.
describe("state badges", () => {
  it.each<[string, () => ReactElement, string]>([
    ["TaskStateBadge CREATED", () => <TaskStateBadge state="CREATED" />, "neutral"],
    ["TaskStateBadge ANALYZING", () => <TaskStateBadge state="ANALYZING" />, "neutral"],
    ["TaskStateBadge RUNNING", () => <TaskStateBadge state="RUNNING" />, "info"],
    ["TaskStateBadge AWAITING_APPROVAL", () => <TaskStateBadge state="AWAITING_APPROVAL" />, "warning"],
    ["TaskStateBadge BLOCKED", () => <TaskStateBadge state="BLOCKED" />, "warning"],
    ["TaskStateBadge BLOCKED on what ends by itself", () => <TaskStateBadge state="BLOCKED" reason="cli_limit" />, "info"],
    ["TaskStateBadge COMPLETED", () => <TaskStateBadge state="COMPLETED" />, "success"],
    ["TaskStateBadge FAILED", () => <TaskStateBadge state="FAILED" />, "danger"],
    ["TaskStateBadge CANCELLED", () => <TaskStateBadge state="CANCELLED" />, "neutral"],
    ["StepStateBadge WAITING", () => <StepStateBadge state="WAITING" />, "warning"],
    ["StepStateBadge SUCCEEDED", () => <StepStateBadge state="SUCCEEDED" />, "success"],
    ["AttemptStateBadge UNKNOWN", () => <AttemptStateBadge state="UNKNOWN" />, "warning"],
    ["AttemptStateBadge FAILED", () => <AttemptStateBadge state="FAILED" />, "danger"],
    ["StatusBadge pending", () => <StatusBadge status="pending" />, "warning"],
    ["StatusBadge approved", () => <StatusBadge status="approved" />, "success"],
    ["AvailabilityBadge online", () => <AvailabilityBadge availability="online" />, "success"],
    ["AvailabilityBadge unreachable", () => <AvailabilityBadge availability="unreachable" />, "warning"],
    ["StateBadge rejected", () => <StateBadge state="rejected" />, "danger"],
  ])("%s has the %s tone", async (_name, ui, tone) => {
    const { container } = await renderWithI18n(asOwner(ui()));
    expect(container.querySelector(".badge")).toHaveClass(`tone-${tone}`);
  });

  it("shows the sign a state has elsewhere in place of its tone's, in the colour of the tone", async () => {
    await renderWithI18n(<><Badge tone="warning" icon={blockedIcon}>Blocked</Badge><Badge tone="warning">Waiting</Badge></>);
    const [own, usual] = ["Blocked", "Waiting"].map((x) => icon(screen.getByText(x))!);
    expect(own).toHaveAttribute("data-tone", "warning");
    expect(own!.innerHTML).not.toBe(usual!.innerHTML);
  });

  it("gives what waits for a person and a card's priority the signs of Waiting for you and of the board", async () => {
    await renderWithI18n(asOwner(<><TaskStateBadge state="AWAITING_APPROVAL" /><PriorityBadge priority="critical" /></>));
    const expected = { "Waiting for you": inboxIcon, Critical: priorityCriticalIcon };
    for (const [text, of] of Object.entries(expected)) {
      const { container, unmount } = await renderWithI18n(<Icon of={of} />);
      expect(icon(screen.getByText(text))!.innerHTML).toBe(container.querySelector("svg")!.innerHTML);
      unmount();
    }
  });

  it("draws every state with a sign of its own, the same whatever the server calls it (KIN-590)", async () => {
    const same: TaskState[][] = [["CREATED", "ANALYZING", "READY"], ["AWAITING_APPROVAL", "BLOCKED"], ["RUNNING", "VERIFYING"], ["COMPLETED"], ["FAILED"], ["CANCELLED"]];
    const signs = [];
    for (const states of same) {
      const { container, unmount } = await renderWithI18n(asOwner(<>{states.map((s) => <TaskStateBadge key={s} state={s} />)}</>));
      const drawn = new Set([...container.querySelectorAll("svg.badge-icon")].map((x) => x.innerHTML));
      expect([states[0], container.querySelectorAll("svg.badge-icon").length, drawn.size]).toEqual([states[0], states.length, 1]);
      signs.push(...drawn);
      unmount();
    }
    expect(new Set(signs).size).toBe(same.length);
  });
});
