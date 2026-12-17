// KIN-484: folded activity of the agent (thinking, tool calls, steps) and long output, as in an IDE's agent panel.
import type { ReactElement } from "react";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { ActivityFold, FoldedOutput } from "./ActivityFold";

describe("ActivityFold", () => {
  it("is a disclosure button: aria-expanded, aria-controls, Enter and Space", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(<ActivityFold title="Thinking" summary="Reading the plan"><p>Body text</p></ActivityFold>);
    const button = screen.getByRole("button", { name: /Thinking/ });
    expect(button).toHaveAttribute("aria-expanded", "false");
    const body = container.querySelector<HTMLElement>(`#${CSS.escape(button.getAttribute("aria-controls")!)}`)!;
    expect(body).toHaveAttribute("hidden");
    button.focus();
    await user.keyboard("{Enter}");
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(body).not.toHaveAttribute("hidden");
    await user.keyboard(" ");
    expect(button).toHaveAttribute("aria-expanded", "false");
    await expectAccessible(container);
  });

  it("names the status and the duration of a step in words", async () => {
    await renderWithI18n(
      <>
        <ActivityFold title="Run tests" kind="tool" status="running">x</ActivityFold>
        <ActivityFold title="Edit file" kind="tool" status="done" durationMs={2000}>x</ActivityFold>
        <ActivityFold title="Build" kind="step" status="failed" durationMs={65_000}>x</ActivityFold>
      </>,
    );
    expect(screen.getByRole("button", { name: /Run tests.*In progress/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Edit file.*Done.*2 sec/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Build.*Failed.*1 min 5 sec/ })).toBeInTheDocument();
  });

  it("stays open while its content streams in", async () => {
    const user = userEvent.setup();
    const { rerender, i18n } = await renderWithI18n(<ActivityFold title="Thinking" summary="a" status="running">one</ActivityFold>);
    const again = (ui: ReactElement) => rerender(<I18nextProvider i18n={i18n}>{ui}</I18nextProvider>);
    await user.click(screen.getByRole("button", { name: /Thinking/ }));
    again(<ActivityFold title="Thinking" summary="b" status="running">one two</ActivityFold>);
    again(<ActivityFold title="Thinking" summary="c" status="done" durationMs={3000}>one two three</ActivityFold>);
    expect(screen.getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("one two three")).toBeVisible();
  });

  it("can be driven by its screen", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn<(open: boolean) => void>();
    const { rerender, i18n } = await renderWithI18n(<ActivityFold title="Thinking" open={false} onOpenChange={onOpenChange}>x</ActivityFold>);
    await user.click(screen.getByRole("button", { name: /Thinking/ }));
    expect(onOpenChange).toHaveBeenCalledWith(true);
    expect(screen.getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "false");
    rerender(<I18nextProvider i18n={i18n}><ActivityFold title="Thinking" open onOpenChange={onOpenChange}>x</ActivityFold></I18nextProvider>);
    expect(screen.getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "true");
  });

  it("keeps no state of its own while the screen drives it", async () => {
    const user = userEvent.setup();
    const { rerender, i18n } = await renderWithI18n(<ActivityFold title="Thinking" open={false} onOpenChange={() => {}}>x</ActivityFold>);
    await user.click(screen.getByRole("button", { name: /Thinking/ }));
    rerender(<I18nextProvider i18n={i18n}><ActivityFold title="Thinking">x</ActivityFold></I18nextProvider>);
    expect(screen.getByRole("button", { name: /Thinking/ })).toHaveAttribute("aria-expanded", "false");
  });

  it("shows markup in a title or body as text", async () => {
    await renderWithI18n(<ActivityFold title="<img src=x onerror=alert(1)>" defaultOpen><FoldedOutput text="<script>x</script>" /></ActivityFold>);
    expect(document.querySelector("img")).toBeNull();
    expect(document.querySelector("script")).toBeNull();
    expect(screen.getByText("<script>x</script>")).toBeVisible();
  });
});

describe("FoldedOutput", () => {
  const lines = (n: number) => Array.from({ length: n }, (_, i) => `line ${i + 1}`).join("\n");

  it("shows short output whole and folds a long one under a button", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(
      <>
        <FoldedOutput text={lines(5)} label="Output A" />
        <FoldedOutput text={lines(40)} label="Output B" />
      </>,
    );
    const buttons = screen.getAllByRole("button");
    expect(buttons).toHaveLength(1);
    expect(buttons[0]).toHaveTextContent("Show all 40 lines");
    expect(buttons[0]).toHaveAttribute("aria-expanded", "false");
    expect(container.querySelector(`#${CSS.escape(buttons[0]!.getAttribute("aria-controls")!)}`)).toHaveTextContent("line 40");
    // Folded, the pane does not scroll, so it is no tab stop; short or opened, it may scroll and takes the keyboard.
    expect(screen.getByLabelText("Output B")).not.toHaveAttribute("tabindex");
    expect(screen.getByLabelText("Output A")).toHaveAttribute("tabindex", "0");
    await user.click(buttons[0]!);
    expect(screen.getByLabelText("Output B")).toHaveAttribute("tabindex", "0");
    expect(buttons[0]).toHaveAttribute("aria-expanded", "true");
    expect(buttons[0]).toHaveTextContent("Show fewer lines");
    await expectAccessible(container);
  });
});
