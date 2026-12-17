// KIN-481: the card of an agent's decision request — the question, the options to pick, what became of it.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { DecisionCard, type DecisionCardProps } from "./DecisionCard";

const options = [
  { id: "copy", label: "Copy to a new table", detail: "Slower, no lock." },
  { id: "alter", label: "Alter in place" },
];
const card = (over: Partial<DecisionCardProps> = {}) => (
  <DecisionCard heading="The agent asks you" question="Which migration path?" options={options} recommended="copy" state="open"
    canAnswer onAnswer={() => {}} status="Answer within 3 days." {...over} />
);

describe("DecisionCard", () => {
  it("offers each option as a button, the recommended one marked, none chosen in advance", async () => {
    const onAnswer = vi.fn<(id: string) => void>();
    const user = userEvent.setup();
    const { container } = await renderWithI18n(card({ onAnswer }));
    const group = screen.getByRole("group", { name: "Which migration path?" });
    // KIN-500: the name holds all the visible text (label, detail, mark), so a voice user can say what they see.
    const copy = within(group).getByRole("button", { name: "Copy to a new table Slower, no lock. Recommended" });
    const alter = within(group).getByRole("button", { name: "Alter in place" });
    for (const b of [copy, alter]) {
      expect(b).not.toHaveAttribute("aria-pressed");
      expect(b).not.toHaveFocus();
      expect(b).not.toHaveClass("primary");
    }
    alter.focus();
    await user.keyboard("{Enter}");
    expect(onAnswer).toHaveBeenCalledWith("alter");
    await expectAccessible(container);
  });

  it("shows the agent's words as text, never as markup", async () => {
    const { container } = await renderWithI18n(card({ question: "<img src=x onerror=alert(1)> **Drop** it?", options: [
      { id: "a", label: "<b>yes</b>" }, { id: "b", label: "no" }] }));
    expect(screen.getByText("<img src=x onerror=alert(1)> **Drop** it?")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "<b>yes</b>" })).toBeInTheDocument();
    expect(container.querySelector("img, b, strong")).toBeNull();
  });

  it("while an answer is sent: the chosen one is busy, the others take no press but keep the focus", async () => {
    const onAnswer = vi.fn<(id: string) => void>();
    const user = userEvent.setup();
    await renderWithI18n(card({ sending: "copy", onAnswer }));
    const copy = screen.getByRole("button", { name: /Copy to a new table/ });
    expect(copy).toHaveAttribute("aria-busy", "true");
    const alter = screen.getByRole("button", { name: "Alter in place" });
    expect(alter).toHaveAttribute("aria-disabled", "true");
    await user.click(alter);
    expect(onAnswer).not.toHaveBeenCalled();
  });

  it("answered: no buttons, the chosen option marked, the state in words", async () => {
    const { container } = await renderWithI18n(card({ state: "answered", answer: "alter", status: "Answered by you." }));
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText("Answered")).toBeInTheDocument();
    const chosen = screen.getByRole("listitem", { name: /Alter in place/ });
    expect(chosen).toHaveTextContent("Chosen");
    expect(screen.getByText("Answered by you.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it.each([["expired", "Expired"], ["cancelled", "Cancelled"]] as const)("%s: the state in words, nothing to press", async (state, word) => {
    await renderWithI18n(card({ state }));
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText(word)).toBeInTheDocument();
  });

  it("open but not for this reader: the options to read, no buttons", async () => {
    await renderWithI18n(card({ canAnswer: false }));
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
  });

  it("speaks Russian", async () => {
    await renderWithI18n(card({ state: "answered", answer: "copy" }), "ru");
    expect(screen.getByText("Есть ответ")).toBeInTheDocument();
    expect(screen.getByRole("listitem", { name: /Copy to a new table/ })).toHaveTextContent("Рекомендуется");
  });
});
