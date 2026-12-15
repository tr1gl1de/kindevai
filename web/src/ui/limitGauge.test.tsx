// KIN-407 criterion 4: a gauge of the current use against a limit, built on ui/Meter.
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { LimitGauge } from "./LimitGauge";

describe("LimitGauge", () => {
  it("is a progressbar named by its label; value, limit, unit and share as text", async () => {
    const { container } = await renderWithI18n(<LimitGauge label="Messages this hour" value={12} limit={60} unit="msg" />);
    const bar = screen.getByRole("progressbar", { name: "Messages this hour" });
    expect(bar).toHaveAttribute("value", "20");
    expect(bar).toHaveAttribute("aria-valuetext", "12 of 60 msg (20%)");
    expect(screen.getByText("12 of 60 msg (20%)")).toBeInTheDocument();
    expect(container.querySelector(".meter")).toHaveClass("meter-ok");
    await expectAccessible(container);
  });

  it("takes its tone from the Meter thresholds and says it in words beside the colour", async () => {
    const { container, rerender } = await renderWithI18n(<LimitGauge label="Disk" value={85} limit={100} unit="GB" />);
    expect(container.querySelector(".meter")).toHaveClass("meter-warning");
    expect(screen.getByText("Near the limit")).toBeInTheDocument();
    rerender(<LimitGauge label="Disk" value={100} limit={100} unit="GB" />);
    expect(container.querySelector(".meter")).toHaveClass("meter-danger");
    expect(screen.getByText("At the limit")).toBeInTheDocument();
    rerender(<LimitGauge label="Disk" value={130} limit={100} unit="GB" />);
    expect(screen.getByText("Over the limit")).toBeInTheDocument();
    expect(screen.getByRole("progressbar", { name: "Disk" })).toHaveAttribute("value", "100");
    rerender(<LimitGauge label="Disk" value={50} limit={100} unit="GB" thresholds={{ warning: 40, danger: 60 }} />);
    expect(container.querySelector(".meter")).toHaveClass("meter-warning");
  });

  it("shows an unknown use or limit as unknown, muted, never as zero", async () => {
    const { container, rerender } = await renderWithI18n(<LimitGauge label="Memory" value={null} limit={8} unit="GB" />);
    const bar = screen.getByRole("progressbar", { name: "Memory" });
    expect(bar).toHaveAttribute("aria-valuetext", "Unknown of 8 GB");
    expect(container.querySelector(".meter")).toHaveClass("meter-muted");
    rerender(<LimitGauge label="Memory" value={3} limit={0} unit="GB" />);
    expect(screen.getByRole("progressbar", { name: "Memory" })).toHaveAttribute("aria-valuetext", "3 GB, no limit");
  });

  it("formats the figures with format and speaks Russian", async () => {
    await renderWithI18n(<LimitGauge label="Хранилище" value={512} limit={2048} format={(v) => `${v / 1024} ГБ`} />, "ru");
    expect(screen.getByRole("progressbar", { name: "Хранилище" })).toHaveAttribute("aria-valuetext", "0.5 ГБ из 2 ГБ (25\u00a0%)");
  });
});
