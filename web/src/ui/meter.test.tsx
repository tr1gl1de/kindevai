import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Meter, meterTone } from "./Meter";

// KIN-143: one meter for every "ratio against a limit" (CLI limits, the Overview limits tile of KIN-158).
describe("Meter", () => {
  it("is a progressbar named by its label with the value as text", () => {
    render(<Meter label="5-hour" value={68.4} valueText="68%" tone="ok" />);
    const bar = screen.getByRole("progressbar", { name: "5-hour" });
    expect(bar).toHaveAttribute("max", "100");
    expect(bar).toHaveAttribute("value", "68.4");
    expect(bar).toHaveAttribute("aria-valuetext", "68%");
    expect(screen.getByText("68%")).toBeInTheDocument();
  });

  it("draws no gauge without data: only the words, readable by a screen reader (KIN-573)", () => {
    const { container, rerender } = render(<Meter label="Weekly" value={null} valueText="—" tone="muted" />);
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    expect(screen.getByText("Weekly")).toBeInTheDocument();
    expect(screen.getByText("—")).not.toHaveAttribute("aria-hidden");
    rerender(<Meter label="Weekly" value={null} valueText="—" tone="muted" size="mini" />);
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    expect(container.querySelector(".meter-mini")).toBeNull(); // no 48 px left empty
    expect(screen.getByText("Weekly: —")).toHaveClass("visually-hidden");
  });

  it("keeps the track of a real 0 %", () => {
    render(<Meter label="Weekly" value={0} valueText="0%" tone="ok" />);
    expect(screen.getByRole("progressbar", { name: "Weekly" })).toHaveAttribute("value", "0");
  });

  it("clamps the fill to 0..100", () => {
    const { container, rerender } = render(<Meter label="Weekly" value={-3} valueText="0%" tone="ok" />);
    expect(screen.getByRole("progressbar", { name: "Weekly" })).toHaveAttribute("value", "0");
    rerender(<Meter label="Weekly" value={140} valueText="100%" tone="danger" />);
    expect(screen.getByRole("progressbar", { name: "Weekly" })).toHaveAttribute("value", "100");
    expect(container.querySelector(".meter")).toHaveClass("meter-danger");
  });

  it("can hide its visible label and value for a compact row (still named)", () => {
    render(<Meter label="claude: 5-hour" value={40} valueText="40%" tone="ok" size="mini" />);
    expect(screen.getByRole("progressbar", { name: "claude: 5-hour" })).toBeInTheDocument();
    expect(screen.queryByText("40%")).not.toBeInTheDocument();
  });

  it("picks the tone by thresholds: warning from 80%, danger from 95%, muted when unknown", () => {
    expect(meterTone(79.9)).toBe("ok");
    expect(meterTone(80)).toBe("warning");
    expect(meterTone(94.9)).toBe("warning");
    expect(meterTone(95)).toBe("danger");
    expect(meterTone(null)).toBe("muted");
    expect(meterTone(50, { warning: 40, danger: 60 })).toBe("warning");
  });
});
