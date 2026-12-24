// KIN-516: the review card — PR link, files, CI, reviewer, Merge / Rework with its reasons, keyboard, live region, EN+RU.
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";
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

  it("names a sensitive file once, first in the list and marked in words, however many files there are (KIN-617)", async () => {
    const files = Array.from({ length: 12 }, (_, i) => `src/f${i}.go`);
    await show(card({ sensitivePaths: ["src/f11.go"], pulls: [{ ...card().pulls[0]!, files, filesTotal: 12 }] }));
    const items = within(screen.getByRole("list", { name: /Files|files/ })).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent("src/f11.go sensitive");
    expect(items.at(-1)).toHaveTextContent("and 4 more");
    expect(screen.getAllByText(/src\/f11\.go/)).toHaveLength(1);
  });

  // The server lists at most 200 files of an attempt (workflow/domain MaxChangedFiles); filesTotal counts them all.
  it("KIN-635: counts the files left out from all that changed, not from the listed ones", async () => {
    const files = Array.from({ length: 200 }, (_, i) => `src/f${i}.go`);
    await show(card({ pulls: [{ ...card().pulls[0]!, files, filesTotal: 500 }] }));
    expect(screen.getByText("500 files changed")).toBeInTheDocument();
    const items = within(screen.getByRole("list", { name: /Files|files/ })).getAllByRole("listitem");
    expect(items.at(-1)).toHaveTextContent("and 492 more");
  });

  it("shows sensitive paths and files outside the plan when the server reports them", async () => {
    await show(card({ sensitivePaths: [".github/workflows/ci.yml"], outsidePlan: ["docs/x.md"] }));
    expect(screen.getByText(/1 sensitive path: \.github\/workflows\/ci\.yml/)).toBeInTheDocument();
    expect(screen.getByText(/1 file outside the plan: docs\/x\.md/)).toBeInTheDocument();
  });

  it.each([["failed", "CI failed"], ["pending", "CI is still running"]] as const)("holds Merge with the reason while CI is %s, not Rework: the server takes it", async (ci, why) => {
    const { onMerge } = await show(card({ ci }));
    const merge = screen.getByRole("button", { name: "Merge into dev" });
    expect(merge).toHaveAttribute("aria-disabled", "true");
    expect(merge).toHaveAccessibleDescription(expect.stringContaining(why));
    await userEvent.click(merge);
    expect(onMerge).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "Rework" }));
    expect(screen.getByRole("textbox", { name: "What should change?" })).toBeInTheDocument();
  });

  it.each([
    ["passed CI", { ci: "passed" }, "Merge into dev"],
    ["red CI", { ci: "failed" }, "Rework"],
    ["running CI", { ci: "pending" }, "Merge into dev"],
  ] as const)("has one primary action with %s", async (_, over, name) => {
    const { container } = await show(card(over));
    const primary = container.querySelectorAll(".button.primary");
    expect(primary).toHaveLength(1);
    expect(primary[0]).toHaveTextContent(name);
  });

  it("while the comment is written, sending it is the primary action", async () => {
    const { container } = await show(card());
    await userEvent.click(screen.getByRole("button", { name: "Rework" }));
    const primary = container.querySelectorAll(".button.primary");
    expect(primary).toHaveLength(1);
    expect(primary[0]).toHaveTextContent("Send back to the agent");
    expect(screen.getByRole("textbox")).toHaveAccessibleDescription(expect.stringContaining("same pull request"));
  });

  it("a double tap merges once, and the card stays held until it is read again", async () => {
    const { onMerge } = await show(card());
    const merge = screen.getByRole("button", { name: "Merge into dev" });
    await userEvent.dblClick(merge);
    await userEvent.click(merge);
    expect(onMerge).toHaveBeenCalledTimes(1);
    expect(merge).toHaveAttribute("aria-disabled", "true");
  });

  it("can be tried again after a refusal", async () => {
    const onMerge = vi.fn<() => Promise<unknown>>(() => Promise.reject(new Error("no")));
    await show(card(), { onMerge });
    await userEvent.click(screen.getByRole("button", { name: "Merge into dev" }));
    await userEvent.click(screen.getByRole("button", { name: "Merge into dev" }));
    expect(onMerge).toHaveBeenCalledTimes(2);
  });

  it.each([
    ["stale_revision", "The pull request changed while you were looking"],
    ["already_decided", "This was already decided"],
    ["not_ready", "The task is not ready for this yet"],
    ["rework_exhausted", "No rework rounds are left"],
    ["forbidden", "Only the Owner can decide"],
    ["internal", "Reload the page before trying again"],
  ])("says in words what %s means and what to do", async (code, words) => {
    await show(card(), { error: new ApiError(409, code, "raw server text") });
    expect(screen.getByRole("alert")).toHaveTextContent(words);
    expect(screen.queryByText("raw server text")).not.toBeInTheDocument();
  });

  it("shows the CI's own text short, as plain text, with the rest on demand", async () => {
    const long = `lint: <img src=x> failed ${"x".repeat(300)}\nsecond line`;
    const { container } = await show(card({ ci: "failed", pulls: [{ ...card().pulls[0]!, ci: "failed", ciDetail: long }] }));
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector(".review-card-ci-detail")!.textContent!.length).toBeLessThanOrEqual(161);
    expect(screen.getByText("Technical details").closest("details")).not.toHaveAttribute("open");
    expect(screen.getByText("Technical details").closest("details")).toHaveTextContent("second line");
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
    expect(screen.getByRole("button", { name: "Слить в dev" })).toHaveAccessibleDescription(expect.stringContaining("CI не прошёл"));
    expect(screen.getByText("Ревьюер одобряет")).toBeInTheDocument();
  });
});

describe("review card states (KIN-583)", () => {
  it("in a repository without CI says so, never that CI passed, and offers Merge", async () => {
    const { onMerge } = await show(card({ ci: "waived", pulls: [{ ...card().pulls[0]!, ci: "waived" }] }));
    expect(screen.getByText("No CI: merge allowed")).toBeInTheDocument();
    expect(screen.queryByText(/CI passed|CI running/)).not.toBeInTheDocument();
    const merge = screen.getByRole("button", { name: "Merge into dev" });
    expect(merge).not.toHaveAttribute("aria-disabled");
    await userEvent.click(merge);
    expect(onMerge).toHaveBeenCalledTimes(1);
  });

  it("says running CI in the words and tone of the pull request's badge, not as a warning", async () => {
    await show(card({ ci: "pending" }));
    expect(screen.getByText("CI running").closest(".badge")).toHaveClass("tone-info");
  });

  it("with red CI and no rounds left says what to do instead of pointing at two closed buttons", async () => {
    await show(card({ ci: "failed", reworkRound: 3 }));
    const why = screen.getByText(/no rework rounds are left/);
    expect(why).toHaveTextContent("on GitHub");
    for (const name of ["Merge into dev", "Rework"]) {
      expect(screen.getByRole("button", { name })).toHaveAccessibleDescription(why.textContent!);
    }
    expect(screen.queryByText(/Send it back with Rework/)).not.toBeInTheDocument();
  });

  it("leaves out a count of zero findings", async () => {
    await show(card({ reviewer: { verdict: "approve", summary: "", findings: 0 } }));
    expect(screen.queryByText(/finding/)).not.toBeInTheDocument();
  });
});
