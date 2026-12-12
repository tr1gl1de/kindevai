// KIN-270: the two charts share their frame: an image with a name, a tooltip, the axis and every value as a table.
import { fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { ColumnChart } from "./ColumnChart";
import { LineChart } from "./LineChart";

const HOUR = 3_600_000;
beforeEach(() => {
  // jsdom has no layout: the plot is 100 px wide from the left edge.
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ left: 0, right: 100, width: 100, top: 0, bottom: 100, height: 100 } as DOMRect);
});
afterEach(() => vi.restoreAllMocks());

const plot = () => document.querySelector(".chart-plot")!;
const point = (clientX: number) => fireEvent(plot(), new MouseEvent("pointermove", { bubbles: true, clientX }));
const tooltip = () => document.querySelector(".chart-tooltip")?.textContent;

describe("ColumnChart", () => {
  const columns = [
    { key: "1", label: "1 Dec", value: 2, text: "2 hr" },
    { key: "2", label: "2 Dec", value: 4, text: "4 hr" },
  ];
  const chart = <ColumnChart columns={columns} label="6 hr over 2 days" middle="Peak 4 hr" data={{ toggle: "Show data", caption: "Hours", columns: ["Day", "Hours"] }} />;

  it("draws columns from zero against the largest", async () => {
    await renderWithI18n(chart);
    expect(screen.getByRole("img", { name: "6 hr over 2 days" })).toBeInTheDocument();
    expect([...document.querySelectorAll("rect")].map((r) => r.getAttribute("height"))).toEqual(["50", "100"]);
    expect(document.querySelector(".chart-axis")).toHaveTextContent("1 DecPeak 4 hr2 Dec");
  });

  it("names the column under the pointer", async () => {
    await renderWithI18n(chart);
    point(20);
    expect(tooltip()).toBe("1 Dec: 2 hr");
    point(100); // the very edge is still the last column
    expect(tooltip()).toBe("2 Dec: 4 hr");
    fireEvent.pointerLeave(plot());
    expect(tooltip()).toBeUndefined();
  });

  it("gives every value as a table", async () => {
    const { container } = await renderWithI18n(chart);
    await userEvent.setup().click(screen.getByText("Show data"));
    const table = screen.getByRole("table", { name: "Hours" });
    expect(within(table).getAllByRole("row").map((r) => r.textContent)).toEqual(["DayHours", "1 Dec2 hr", "2 Dec4 hr"]);
    await expectAccessible(container);
  });

  it("stays flat on the baseline when there is nothing to show", async () => {
    await renderWithI18n(<ColumnChart columns={[{ key: "1", label: "1 Dec", value: 0, text: "0 hr" }]} label="Nothing" data={{ toggle: "Show data", caption: "Hours", columns: ["Day", "Hours"] }} />);
    expect(document.querySelector("rect")).toHaveAttribute("height", "0");
  });
});

describe("LineChart", () => {
  const points = [0, 1, 2, 10].map((h, i) => ({ at: h * HOUR, percent: 50 + i * 10 }));
  const chart = (
    <LineChart points={points} start={0} maxGap={2 * HOUR} guides={[{ percent: 75, label: "75%", tone: "warning" }]} label="From 50% to 80%"
      axis={["0:00", "10:00"]} describe={(i) => `${points[i]!.percent}%`} data={{ toggle: "Show data", caption: "Use", columns: ["Day", "Used"], rows: [["1 Dec", "80%"]] }} />
  );

  it("joins neighbouring points and leaves a gap where nothing was measured", async () => {
    await renderWithI18n(chart);
    expect(screen.getByRole("img", { name: "From 50% to 80%" })).toBeInTheDocument();
    expect(document.querySelector(".chart-line")!.getAttribute("d")).toBe("M0.000,50.000L10.000,40.000L20.000,30.000M100.000,20.000");
  });

  it("names its guides in text and describes the point nearest to the pointer", async () => {
    await renderWithI18n(chart);
    expect(document.querySelector(".chart-guide-label")).toHaveTextContent("75%");
    point(90);
    expect(tooltip()).toBe("80%");
    expect(document.querySelector(".chart-crosshair")).toHaveAttribute("x1", "100");
  });

  it("draws nothing without points", async () => {
    const { container } = await renderWithI18n(<LineChart points={[]} start={0} maxGap={HOUR} label="" axis={["", ""]} describe={() => ""} data={{ toggle: "", caption: "", columns: [], rows: [] }} />);
    expect(container).toBeEmptyDOMElement();
  });
});
