// KIN-407: the Slider of a limit setting (criteria 1–3, 5–6): a native range with a number twin, keyboard, reset, clamping.
import { fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Slider } from "./Slider";

function Harness({ initial = 10, onChange, ...rest }: { initial?: number; onChange?: (v: number) => void } & Partial<Parameters<typeof Slider>[0]>) {
  const [value, setValue] = useState(initial);
  return (
    <Slider
      label="Answer timeout"
      unit="min"
      min={1}
      max={60}
      step={1}
      defaultValue={10}
      {...rest}
      value={value}
      onChange={(v) => {
        onChange?.(v);
        setValue(v);
      }}
    />
  );
}

const range = (name = "Answer timeout") => screen.getByRole("slider", { name });
const typed = () => screen.getByRole("spinbutton", { name: "Answer timeout: exact value" });

describe("Slider", () => {
  it("criterion 1: a labelled native range and a number twin, with the formatted value and unit as value text", async () => {
    const { container } = await renderWithI18n(<Harness initial={25} />);
    const r = range();
    expect(r).toHaveAttribute("type", "range");
    expect(r).toHaveAttribute("min", "1");
    expect(r).toHaveAttribute("max", "60");
    expect(r).toHaveAttribute("step", "1");
    expect(r).toHaveValue("25");
    expect(r).toHaveAttribute("aria-valuetext", "25 min");
    expect(typed()).toHaveValue(25);
    expect(screen.getByText("25 min")).toBeInTheDocument(); // the live preview beside the label
    await expectAccessible(container);
  });

  it("criterion 1: moves by the keyboard — arrows by a step, PageUp/PageDown by a tenth, Home/End to the ends", async () => {
    const changes: number[] = [];
    await renderWithI18n(<Harness initial={10} onChange={(v) => changes.push(v)} />);
    const r = range();
    for (const key of ["ArrowRight", "ArrowUp", "ArrowLeft", "ArrowDown", "PageUp", "PageDown", "End", "Home"]) fireEvent.keyDown(r, { key });
    expect(changes).toEqual([11, 12, 11, 10, 16, 10, 60, 1]);
    expect(r).toHaveAttribute("aria-valuetext", "1 min");
  });

  it("criterion 1: formats the value with valueText and shows the current use as a marker", async () => {
    await renderWithI18n(
      <Harness label="Output limit" unit="MB" min={0} max={2048} step={64} initial={512} defaultValue={512} valueText={(v) => `${v / 1024} GB`} marker={{ value: 300, label: "In use" }} />,
    );
    const r = range("Output limit");
    expect(r).toHaveAttribute("aria-valuetext", "0.5 GB");
    expect(screen.getByText("In use: 0.29296875 GB")).toBeInTheDocument();
    expect(r).toHaveAccessibleDescription("In use: 0.29296875 GB");
  });

  it("criterion 2: shows reset only when the value differs from the default and announces it politely", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Harness initial={10} />);
    expect(screen.queryByRole("button", { name: /Reset/ })).toBeNull();
    fireEvent.keyDown(range(), { key: "End" });
    const reset = screen.getByRole("button", { name: "Reset to 10 min: Answer timeout" });
    expect(reset).toHaveTextContent("Reset to 10 min");
    await user.click(reset);
    expect(range()).toHaveValue("10");
    expect(screen.queryByRole("button", { name: /Reset/ })).toBeNull();
    expect(range()).toHaveFocus(); // the button is gone, so focus stays on the control
    const status = screen.getByRole("status");
    expect(status).toHaveAttribute("aria-live", "polite");
    expect(status).toHaveTextContent("Answer timeout reset to 10 min");
  });

  it("criterion 3: sends a typed value only when it is valid; clamps the rest on leaving and says so politely", async () => {
    const onChange = vi.fn<(v: number) => void>();
    const user = userEvent.setup();
    await renderWithI18n(<Harness initial={10} onChange={onChange} />);
    const input = typed();
    expect(input).toHaveAccessibleDescription("From 1 to 60 min.");
    await user.clear(input);
    await user.type(input, "75");
    expect(onChange).not.toHaveBeenCalledWith(75);
    expect(onChange).not.toHaveBeenCalledWith(0); // the cleared field sends nothing
    expect(range()).toHaveValue("7"); // the last valid figure typed
    await user.tab(); // leaving clamps to the nearest allowed value
    expect(onChange).toHaveBeenLastCalledWith(60);
    expect(input).toHaveValue(60);
    expect(screen.getByRole("status")).toHaveTextContent("Answer timeout set to 60 min, the nearest allowed value.");

    onChange.mockClear();
    await user.clear(input); // empty: nothing is sent, leaving restores the value
    await user.tab();
    expect(onChange).not.toHaveBeenCalled();
    expect(input).toHaveValue(60);
  });

  it("criterion 3: snaps a typed value onto the step and never sends one between steps", async () => {
    const onChange = vi.fn<(v: number) => void>();
    const user = userEvent.setup();
    await renderWithI18n(<Harness label="Interval" unit="s" min={15} max={3600} step={15} initial={60} defaultValue={60} onChange={onChange} />);
    const input = screen.getByRole("spinbutton", { name: "Interval: exact value" });
    expect(input).toHaveAccessibleDescription("From 15 to 3,600 s, in steps of 15.");
    await user.clear(input);
    await user.type(input, "100");
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenLastCalledWith(105);
  });

  it("criterion 3: a move of the range replaces what was typed and not yet sent", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Harness initial={10} />);
    await user.clear(typed());
    await user.type(typed(), "99");
    fireEvent.keyDown(range(), { key: "Home" });
    expect(typed()).toHaveValue(1);
  });

  it("criterion 3: picks a preset from a segmented block", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<Harness initial={10} presets={[{ value: 5, label: "5" }, { value: 15, label: "15" }, { value: 30, label: "30" }]} />);
    await user.click(screen.getByRole("radio", { name: "15" }));
    expect(range()).toHaveValue("15");
    expect(screen.getByRole("radio", { name: "15" })).toBeChecked();
    expect(screen.getByRole("group", { name: "Answer timeout: presets" })).toBeInTheDocument();
  });

  it("criterion 6: speaks Russian", async () => {
    const { container } = await renderWithI18n(<Harness initial={20} unit="мин" label="Время ответа" />, "ru");
    expect(screen.getByRole("button", { name: "Сбросить до 10 мин: Время ответа" })).toHaveTextContent("Сбросить до 10 мин");
    expect(screen.getByRole("spinbutton", { name: "Время ответа: точное значение" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("disables both controls together and offers no reset", async () => {
    await renderWithI18n(<Harness disabled initial={30} />);
    expect(range()).toBeDisabled();
    expect(typed()).toBeDisabled();
    expect(screen.queryByRole("button", { name: /Reset/ })).toBeNull();
  });
});
