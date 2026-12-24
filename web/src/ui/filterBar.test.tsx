import { act, fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { I18nextProvider } from "react-i18next";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, fill, renderWithI18n } from "../test/render";
import { stubViewport } from "../test/viewport";
import { SelectField } from "./Field";
import { FilterBar, FilterCheck, FilterText } from "./FilterBar";
import { Segmented } from "./Segmented";

const changed = vi.fn<(what: Record<string, unknown>) => void>();
const none = { mine: false, state: "", text: "", blocked: false };
function Filters() {
  const [f, setF] = useState(none);
  const set = (patch: Partial<typeof none>) => {
    changed(patch);
    setF((x) => ({ ...x, ...patch }));
  };
  const active = [f.state, f.text, f.blocked].filter(Boolean).length;
  return (
    <FilterBar
      label="Filter tasks"
      active={active}
      onClear={() => set(none)}
      lead={<Segmented label="Show" value={f.mine} onChange={(mine) => set({ mine })} options={[{ value: false, label: "All" }, { value: true, label: "Mine" }]} />}
    >
      <SelectField label="State" value={f.state} onChange={(e) => set({ state: e.target.value })}>
        <option value="">Any</option>
        <option value="ready">Ready</option>
      </SelectField>
      <FilterText label="Title" value={f.text} onChange={(text) => set({ text })} />
      <FilterCheck label="Blocked only" checked={f.blocked} onChange={(blocked) => set({ blocked })} />
    </FilterBar>
  );
}
beforeEach(() => changed.mockClear());

describe("FilterBar (KIN-270)", () => {
  it("applies each filter at once and offers to clear them", async () => {
    const { container } = await renderWithI18n(<Filters />);
    const user = userEvent.setup();
    const bar = screen.getByRole("form", { name: "Filter tasks" });
    expect(screen.queryByRole("button")).not.toBeInTheDocument(); // neither Apply nor Clear
    await user.click(within(screen.getByRole("group", { name: "Show" })).getByRole("radio", { name: "Mine" }));
    await user.selectOptions(within(bar).getByLabelText("State"), "Ready");
    await user.click(within(bar).getByLabelText("Blocked only"));
    expect(changed.mock.calls.flat()).toEqual([{ mine: true }, { state: "ready" }, { blocked: true }]);
    await expectAccessible(container);
    await user.click(within(bar).getByRole("button", { name: "Clear filters" }));
    expect(within(bar).getByLabelText("State")).toHaveValue("");
    expect(bar).toContainElement(document.activeElement as HTMLElement);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("applies typed text on Enter and when the field is left, once", async () => {
    await renderWithI18n(<Filters />);
    const user = userEvent.setup();
    const title = screen.getByLabelText("Title");
    await fill(user, title, "csv");
    await user.keyboard("{Enter}");
    expect(changed.mock.calls).toEqual([[{ text: "csv" }]]);
    await user.paste(" export");
    await user.tab();
    expect(changed.mock.calls).toEqual([[{ text: "csv" }], [{ text: "csv export" }]]);
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(title).toHaveValue("");
  });

  it("applies typed text after a pause", async () => {
    await renderWithI18n(<Filters />);
    vi.useFakeTimers();
    try {
      fireEvent.change(screen.getByLabelText("Title"), { target: { value: "c" } });
      act(() => vi.advanceTimersByTime(200));
      fireEvent.change(screen.getByLabelText("Title"), { target: { value: "cs" } });
      act(() => vi.advanceTimersByTime(200));
      expect(changed).not.toHaveBeenCalled();
      act(() => vi.advanceTimersByTime(200));
      expect(changed.mock.calls).toEqual([[{ text: "cs" }]]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps what is typed while an earlier value is still on its way to the address", async () => {
    const field = (value: string) => <FilterText label="Title" value={value} onChange={(v) => changed({ v })} />;
    const { i18n, rerender } = await renderWithI18n(field(""));
    const arrive = (value: string) => rerender(<I18nextProvider i18n={i18n}>{field(value)}</I18nextProvider>);
    const user = userEvent.setup();
    const title = screen.getByLabelText("Title");
    await fill(user, title, "abc ");
    await user.keyboard("{Enter}");
    expect(changed).toHaveBeenLastCalledWith({ v: "abc" }); // sent without the space around it
    expect(title).toHaveValue("abc ");
    await user.paste("d");
    arrive("abc");
    expect(title).toHaveValue("abc d");
    arrive(""); // changed elsewhere: the Back button
    expect(title).toHaveValue("");
    arrive("abc");
    expect(title).toHaveValue("abc");
  });

  describe("on a phone", () => {
    beforeEach(() => {
      vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
    });
    afterEach(() => vi.unstubAllGlobals());

    it("keeps the main filter in view and opens the others in a sheet that applies at once", async () => {
      await renderWithI18n(<Filters />, "ru");
      const user = userEvent.setup();
      expect(screen.getByRole("group", { name: "Show" })).toBeInTheDocument();
      expect(screen.queryByLabelText("State")).not.toBeInTheDocument();
      const button = screen.getByRole("button", { name: "Фильтры" });
      await user.click(button);
      const sheet = screen.getByRole("dialog", { name: "Filter tasks" });
      await user.selectOptions(within(sheet).getByLabelText("State"), "Ready");
      expect(changed).toHaveBeenLastCalledWith({ state: "ready" });
      await expectAccessible(document.body);
      await user.click(within(sheet).getByRole("button", { name: "Показать" }));
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Фильтры: 1" })).toHaveFocus();
    });

    it("does not lose text typed right before Escape", async () => {
      await renderWithI18n(<Filters />);
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Filters" }));
      await fill(user, screen.getByLabelText("Title"), "csv");
      await user.keyboard("{Escape}");
      expect(changed.mock.calls).toEqual([[{ text: "csv" }]]);
      expect(screen.getByRole("button", { name: "Filters: 1" })).toBeInTheDocument();
    });
  });
});

// KIN-634: the sheet goes away with the narrow line, and does not come back by itself.
describe("a window widened while the sheet is open", () => {
  it("leaves the sheet shut when it is narrowed again", async () => {
    const viewport = stubViewport(390);
    try {
      await renderWithI18n(<Filters />);
      const user = userEvent.setup();
      await user.click(screen.getByRole("button", { name: "Filters" }));
      expect(screen.getByRole("dialog", { name: "Filter tasks" })).toBeInTheDocument();
      act(() => viewport.resize(1024));
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByLabelText("State")).toBeInTheDocument();
      act(() => viewport.resize(390));
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Filters" })).toBeInTheDocument();
    } finally {
      viewport();
    }
  });
});

// KIN-586: a narrow pane in a wide window: the line measures itself.
describe("a line too short for its fields", () => {
  afterEach(() => vi.restoreAllMocks());

  it.each([
    [600, false],
    [1000, true],
  ])("of %d px keeps the fields in it: %s", async (width, inLine) => {
    vi.spyOn(HTMLFormElement.prototype, "clientWidth", "get").mockReturnValue(width);
    await renderWithI18n(
      <FilterBar label="Filter" active={2} onClear={() => {}} collapseBelow={940}>
        <SelectField label="State">
          <option value="">Any</option>
        </SelectField>
      </FilterBar>,
    );
    expect(screen.queryByRole("combobox", { name: "State" }) !== null).toBe(inLine);
    expect(screen.queryByRole("button", { name: "Filters: 2" }) !== null).toBe(!inLine);
    expect(screen.queryByRole("button", { name: "Clear filters" }) !== null).toBe(inLine);
  });
});

// KIN-634: where the fields would take more than two lines the bar is compact, by its own width in text units.
describe("a compact bar in a narrow container", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    document.documentElement.style.fontSize = "";
  });
  const bar = (named?: string[]) => (
    <FilterBar label="Filter" active={named?.length ?? 0} named={named} collapseBelow="37.5rem">
      <SelectField label="State">
        <option value="">Any</option>
      </SelectField>
    </FilterBar>
  );

  it.each([
    ["16px", 599, false],
    ["16px", 600, true],
    ["32px", 1100, false],
  ])("with %s text and %d px keeps the fields in the line: %s", async (font, width, inLine) => {
    document.documentElement.style.fontSize = font;
    vi.spyOn(HTMLFormElement.prototype, "clientWidth", "get").mockReturnValue(width);
    await renderWithI18n(bar());
    expect(screen.queryByRole("combobox", { name: "State" }) !== null).toBe(inLine);
  });

  it("names the set filters under the button, which gets the focus back from the sheet", async () => {
    vi.spyOn(HTMLFormElement.prototype, "clientWidth", "get").mockReturnValue(400);
    const { container } = await renderWithI18n(bar(["Project: Alpha", "Actor: carol"]));
    const user = userEvent.setup();
    const button = screen.getByRole("button", { name: "Filters: 2" });
    expect(button).toHaveAccessibleDescription("Project: Alpha · Actor: carol");
    await expectAccessible(container);
    button.focus();
    await user.keyboard("{Enter}");
    const sheet = screen.getByRole("dialog", { name: "Filter" });
    expect(sheet).toContainElement(document.activeElement as HTMLElement);
    await user.keyboard("{Escape}");
    expect(button).toHaveFocus();
  });
});
