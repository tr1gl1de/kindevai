// KIN-161: a new timeline item is highlighted; the items already there when the list opened are not.
import { render, screen } from "@testing-library/react";
import { useRef } from "react";
import { describe, expect, it } from "vitest";
import { useHighlightNew } from "./useHighlightNew";

function List({ items }: { items: string[] }) {
  const ref = useRef<HTMLOListElement>(null);
  useHighlightNew(ref, items);
  return (
    <ol ref={ref}>
      {items.map((i) => (
        <li key={i}>{i}</li>
      ))}
    </ol>
  );
}

describe("useHighlightNew", () => {
  it("marks only the items added after the first render", () => {
    const { rerender } = render(<List items={["a", "b"]} />);
    expect(screen.getByText("a")).not.toHaveAttribute("data-fresh");
    expect(screen.getByText("b")).not.toHaveAttribute("data-fresh");
    rerender(<List items={["a", "b", "c"]} />);
    expect(screen.getByText("c")).toHaveAttribute("data-fresh", "true");
    expect(screen.getByText("a")).not.toHaveAttribute("data-fresh");
  });

  it("marks the first item of a list that started empty", () => {
    const { rerender } = render(<List items={[]} />);
    rerender(<List items={["x"]} />);
    expect(screen.getByText("x")).toHaveAttribute("data-fresh", "true");
  });
});
