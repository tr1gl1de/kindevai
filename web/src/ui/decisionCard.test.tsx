// KIN-481: the card of an agent's decision request — the question, the options to pick, what became of it.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { DecisionCard, WORDS, type DecisionCardProps } from "./DecisionCard";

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
    const copy = within(group).getByRole("button", { name: "Copy to a new table Recommended" });
    expect(copy).toHaveAccessibleDescription("Slower, no lock.");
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

  it("keeps the name short however long the detail is, and ids unique across cards (KIN-500)", async () => {
    const long = "x".repeat(1000);
    const opts = [{ id: "copy", label: "Copy to a new table", detail: long }, { id: "alter", label: "Alter in place" }];
    const { container } = await renderWithI18n(<>{card({ options: opts })}{card({ options: opts })}</>);
    const buttons = screen.getAllByRole("button", { name: "Copy to a new table Recommended" });
    expect(buttons).toHaveLength(2);
    expect(buttons[0]).toHaveAccessibleDescription(long);
    const ids = [...container.querySelectorAll("[id]")].map((e) => e.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const b of buttons) expect(b.contains(container.querySelector(`#${CSS.escape(b.getAttribute("aria-describedby") ?? "")}`))).toBe(false);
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

  // KIN-515: the reader may answer in their own words.
  it("sends the reader's own words: a labelled field, Send, Ctrl+Enter; empty sends nothing", async () => {
    const onAnswerText = vi.fn<(text: string) => void>();
    const user = userEvent.setup();
    const { container } = await renderWithI18n(card({ onAnswerText }));
    const field = screen.getByRole("textbox", { name: "Or answer in your own words" });
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    await user.type(field, "   ");
    expect(send).toBeDisabled();
    await user.type(field, "Neither, use a queue");
    await user.click(send);
    expect(onAnswerText).toHaveBeenLastCalledWith("Neither, use a queue");
    await user.click(field);
    await user.keyboard("{Control>}{Enter}{/Control}");
    expect(onAnswerText).toHaveBeenCalledTimes(2);
    await expectAccessible(container);
  });

  it("offers no field when the card takes no words (a confirmation)", async () => {
    await renderWithI18n(card());
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("while words are sent: the button is busy, a status says so politely", async () => {
    const onAnswerText = vi.fn<(text: string) => void>();
    const user = userEvent.setup();
    await renderWithI18n(card({ onAnswerText, sending: WORDS }));
    await user.type(screen.getByRole("textbox"), "x");
    expect(screen.getByRole("status")).toHaveTextContent("Sending your answer.");
    await user.click(screen.getByRole("button", { name: /Sending/ }));
    expect(onAnswerText).not.toHaveBeenCalled();
  });

  it("an answer in words is shown as text, never markup", async () => {
    const { container } = await renderWithI18n(card({ state: "answered", answerText: "<img src=x onerror=alert(1)> do **this**" }));
    expect(screen.getByText("Your own words")).toBeInTheDocument();
    expect(screen.getByText("<img src=x onerror=alert(1)> do **this**")).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
  });

  it("speaks Russian in the field", async () => {
    await renderWithI18n(card({ onAnswerText: () => {} }), "ru");
    expect(screen.getByRole("textbox", { name: "Или ответьте своими словами" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Отправить" })).toBeInTheDocument();
  });
});
