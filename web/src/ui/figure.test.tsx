// KIN-341: a number that changes on a screen that is open comes from the side of the change; a number shown for the first
// time stands still, and so does everything with reduced motion or in a tab nobody looks at.
import { StrictMode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { stubMotion } from "../test/motion";
import { Figure } from "./Figure";

let motion: ReturnType<typeof stubMotion>;
afterEach(() => {
  motion.restore();
  vi.restoreAllMocks();
});
function change(from: number, to: number) {
  const view = render(<Figure value={from}>{from}</Figure>);
  expect(motion.played).toEqual([]);
  view.rerender(<Figure value={to}>{to}</Figure>);
  expect(screen.getByText(String(to))).toBeInTheDocument(); // at once, whatever moves
}

describe("Figure", () => {
  it.each([[2, 3, "translateY(50%)"], [3, 2, "translateY(-50%)"]])("goes from %i to %i from the side of the change", (from, to, transform) => {
    motion = stubMotion();
    change(from, to);
    expect(motion.played.map((p) => [p.from, p.options.duration])).toEqual([[{ opacity: 0, transform }, 240]]);
  });

  it("stays still while the amount changes but the text does not, and then knows the way", () => {
    motion = stubMotion();
    const view = render(<StrictMode><Figure value={3600}>1 hr</Figure></StrictMode>);
    view.rerender(<StrictMode><Figure value={3700}>1 hr</Figure></StrictMode>);
    expect(motion.played).toEqual([]);
    view.rerender(<StrictMode><Figure value={5400}>1.5 hr</Figure></StrictMode>);
    expect(motion.played.map((p) => p.from.transform)).toEqual(["translateY(50%)"]);
  });

  it("stays still for the same number", () => {
    motion = stubMotion();
    change(3, 3);
    expect(motion.played).toEqual([]);
  });

  it("stays still with reduced motion", () => {
    motion = stubMotion({ reduced: true });
    change(2, 3);
    expect(motion.played).toEqual([]);
  });

  it("stays still in a tab nobody looks at", () => {
    motion = stubMotion();
    vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    change(2, 3);
    expect(motion.played).toEqual([]);
  });
});
