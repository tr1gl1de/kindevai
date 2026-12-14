// KIN-161: a new timeline item is highlighted; the items already there when the list opened are not.
import { render, screen } from "@testing-library/react";
import { StrictMode, useRef } from "react";
import { describe, expect, it } from "vitest";
import { useHighlightNew } from "./useHighlightNew";

function List({ items }: { items?: string[] }) {
  const ref = useRef<HTMLOListElement>(null);
  useHighlightNew(ref, items);
  return (
    <ol ref={ref}>
      {items?.map((i) => (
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

  it("does not mark what comes back or moves up into view (KIN-341)", () => {
    function Top({ items }: { items: string[] }) {
      const ref = useRef<HTMLOListElement>(null);
      useHighlightNew(ref, items);
      return <ol ref={ref}>{items.slice(0, 2).map((i) => <li key={i}>{i}</li>)}</ol>;
    }
    const { rerender } = render(<StrictMode><Top items={["a", "b", "c"]} /></StrictMode>);
    rerender(<StrictMode><Top items={["b", "c"]} /></StrictMode>);
    expect(screen.getByText("c")).not.toHaveAttribute("data-fresh");
    rerender(<StrictMode><Top items={["a", "d"]} /></StrictMode>);
    expect(screen.getByText("a")).not.toHaveAttribute("data-fresh");
    expect(screen.getByText("d")).toHaveAttribute("data-fresh", "true");
  });

  it("does not take the first answer for news (KIN-341)", () => {
    const { rerender } = render(<List />);
    rerender(<List items={["a"]} />);
    expect(screen.getByText("a")).not.toHaveAttribute("data-fresh");
    rerender(<List items={["b", "a"]} />);
    expect(screen.getByText("b")).toHaveAttribute("data-fresh", "true");
    expect(screen.getByText("a")).not.toHaveAttribute("data-fresh");
  });
});
