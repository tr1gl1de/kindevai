// KIN-516: the review card — PR link, files, CI, reviewer, Merge / Rework with its reasons, keyboard, live region, EN+RU.
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { describe, expect, it, vi } from "vitest";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { expectAccessible } from "../../test/render";
import { ReviewCard, type ReviewCardProps } from "./ReviewCard";
import type { ReviewCardData } from "../../api/types";

const card = (over: Partial<ReviewCardData> = {}): ReviewCardData => ({
  approvalId: "ap1", fingerprint: "fp1", planRevision: 1, planHash: "h".repeat(64), risk: "L2", canDecide: true, ci: "passed",
  pulls: [{ repository: "acme/api", branch: "feature/x", base: "dev", number: 7, url: "https://github.com/acme/api/pull/7",
    files: ["src/a.go", "src/b.go"], filesTotal: 2, ci: "passed", merged: false }],
  reviewer: { verdict: "approve", summary: "Looks right.", findings: 2 }, reworkRound: 0, reworkLimit: 3, ...over,
});

async function show(c: ReviewCardData, props: Partial<ReviewCardProps> = {}, locale: Locale = "en") {
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  const onMerge = vi.fn<() => Promise<unknown>>(() => Promise.resolve({}));
  const onRework = vi.fn<(s: string) => Promise<unknown>>(() => Promise.resolve({}));
  const out = render(
    <I18nextProvider i18n={i18n}>
      <ReviewCard card={c} onMerge={onMerge} onRework={onRework} {...props} />
    </I18nextProvider>,
  );
  return { ...out, onMerge, onRework };
}

describe("review card (KIN-516)", () => {
  it("shows the pull request link, files, CI and the reviewer's verdict", async () => {
    await show(card());
    const link = screen.getByRole("link", { name: /acme\/api #7/ });
    expect(link).toHaveAttribute("href", "https://github.com/acme/api/pull/7");
    expect(link).toHaveAttribute("rel", expect.stringContaining("noopener"));
    expect(screen.getByText("2 files changed")).toBeInTheDocument();
    expect(screen.getByText("src/a.go")).toBeInTheDocument();
    expect(screen.getByText("CI passed")).toBeInTheDocument();
    expect(screen.getByText("Reviewer approves")).toBeInTheDocument();
    expect(screen.getByText(/2 findings/)).toBeInTheDocument();
  });

  it("shows sensitive paths and files outside the plan when the server reports them", async () => {
    await show(card({ sensitivePaths: [".github/workflows/ci.yml"], outsidePlan: ["docs/x.md"] }));
    expect(screen.getByText(/1 sensitive path: \.github\/workflows\/ci\.yml/)).toBeInTheDocument();
    expect(screen.getByText(/1 file outside the plan: docs\/x\.md/)).toBeInTheDocument();
  });

  it.each([["failed", "CI is red"], ["pending", "CI is still running"]] as const)("disables Merge and Rework with the reason while CI is %s", async (ci, why) => {
    const { onMerge } = await show(card({ ci }));
    const merge = screen.getByRole("button", { name: "Merge into dev" });
    const rework = screen.getByRole("button", { name: "Rework" });
    for (const b of [merge, rework]) {
      expect(b).toHaveAttribute("aria-disabled", "true");
      expect(b).toHaveAccessibleDescription(expect.stringContaining(why));
    }
    await userEvent.click(merge);
    await userEvent.click(rework);
    expect(onMerge).not.toHaveBeenCalled();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("merges through the existing approval and tells the live region", async () => {
    const { onMerge } = await show(card());
    await userEvent.click(screen.getByRole("button", { name: "Merge into dev" }));
    expect(onMerge).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Merge approved."));
  });

  it("Rework needs a comment, sends it and says so", async () => {
    const { onRework } = await show(card());
    await userEvent.click(screen.getByRole("button", { name: "Rework" }));
    const send = screen.getByRole("button", { name: "Send back to the agent" });
    expect(send).toBeDisabled();
    await userEvent.type(screen.getByRole("textbox", { name: "What should change?" }), "  rename the helper ");
    await userEvent.click(send);
    expect(onRework).toHaveBeenCalledWith("rename the helper");
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Sent back to the agent"));
  });

  it("Escape closes the comment and returns the focus to Rework", async () => {
    await show(card());
    const rework = screen.getByRole("button", { name: "Rework" });
    await userEvent.click(rework);
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(rework).toHaveFocus();
  });

  it("explains an exhausted rework budget and offers no comment", async () => {
    await show(card({ reworkRound: 3 }));
    const rework = screen.getByRole("button", { name: "Rework" });
    expect(rework).toHaveAttribute("aria-disabled", "true");
    expect(rework).toHaveAccessibleDescription(expect.stringContaining("No rework round is left"));
  });

  it("offers a reader who is not the Owner no buttons", async () => {
    await show(card({ canDecide: false }));
    expect(screen.queryByRole("button", { name: "Merge into dev" })).not.toBeInTheDocument();
    expect(screen.getByText(/Only the Owner merges/)).toBeInTheDocument();
  });

  it("is accessible and keeps the phone layout hooks", async () => {
    const { container } = await show(card());
    await expectAccessible(container);
    expect(container.querySelector(".review-card-actions .button")).not.toBeNull();
  });

  it("speaks Russian", async () => {
    await show(card({ ci: "failed" }), {}, "ru");
    expect(screen.getByRole("button", { name: "Влить в dev" })).toHaveAccessibleDescription(expect.stringContaining("CI красный"));
    expect(screen.getByText("Ревьюер одобряет")).toBeInTheDocument();
  });
});
