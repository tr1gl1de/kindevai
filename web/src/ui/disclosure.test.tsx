// KIN-585: one disclosure for the whole interface, on the browser's <details>.
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Disclosure } from "./Disclosure";

const details = () => screen.getByText("Body").closest("details")!;
// jsdom toggles <details> on a click of its summary and fires `toggle` later.
const toggled = () => new Promise((done) => setTimeout(done, 10));

describe("Disclosure", () => {
  it("is a native details with a summary that carries the title and the short summary", async () => {
    render(<Disclosure title="Plan" meta="4 steps">Body</Disclosure>);
    const summary = screen.getByText("Plan").closest("summary")!;
    expect(summary).toHaveTextContent("4 steps");
    expect(summary.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(details()).not.toHaveAttribute("open");
    await userEvent.click(summary);
    expect(details()).toHaveAttribute("open");
  });

  it("is one of three looks, the quiet line by default", () => {
    const { rerender } = render(<Disclosure title="Plan">Body</Disclosure>);
    expect(details()).toHaveClass("disclosure", "disclosure-inline");
    rerender(<Disclosure title="Plan" variant="section" className="card">Body</Disclosure>);
    expect(details()).toHaveClass("disclosure-section", "card");
    rerender(<Disclosure title="Plan" variant="technical">Body</Disclosure>);
    expect(details()).toHaveClass("disclosure-technical");
  });

  it("stays open while its data is read again", async () => {
    const { rerender } = render(<Disclosure title="Plan" meta="4 steps">Body</Disclosure>);
    await userEvent.click(screen.getByText("Plan"));
    await toggled();
    rerender(<Disclosure title="Plan" meta="5 steps">Body</Disclosure>);
    expect(details()).toHaveAttribute("open");
  });

  it("opens when it has something to reveal, and never shuts by itself afterwards", async () => {
    const { rerender } = render(<Disclosure title="Advanced">Body</Disclosure>);
    rerender(<Disclosure title="Advanced" reveal>Body</Disclosure>);
    expect(details()).toHaveAttribute("open");
    rerender(<Disclosure title="Advanced" reveal={false}>Body</Disclosure>);
    expect(details()).toHaveAttribute("open");
    await userEvent.click(screen.getByText("Advanced"));
    await toggled();
    expect(details()).not.toHaveAttribute("open");
    rerender(<Disclosure title="Advanced" reveal>Body</Disclosure>);
    expect(details()).toHaveAttribute("open");
  });

  it("starts open when asked, and follows the browser (find in page opens it)", async () => {
    const onOpenChange = vi.fn<(open: boolean) => void>();
    render(<Disclosure title="Steps" defaultOpen onOpenChange={onOpenChange}>Body</Disclosure>);
    expect(details()).toHaveAttribute("open");
    await toggled();
    expect(onOpenChange).not.toHaveBeenCalled();
    details().open = false;
    fireEvent(details(), new Event("toggle"));
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    details().open = true;
    fireEvent(details(), new Event("toggle"));
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
  });

  it("can be driven by its screen", async () => {
    const onOpenChange = vi.fn<(open: boolean) => void>();
    const { rerender } = render(<Disclosure title="Paths" open={false} onOpenChange={onOpenChange}>Body</Disclosure>);
    await userEvent.click(screen.getByText("Paths"));
    await toggled();
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    rerender(<Disclosure title="Paths" open onOpenChange={onOpenChange}>Body</Disclosure>);
    expect(details()).toHaveAttribute("open");
    rerender(<Disclosure title="Paths" open={false} onOpenChange={onOpenChange}>Body</Disclosure>);
    expect(details()).not.toHaveAttribute("open");
  });

  it("does not take a nested one's opening for its own", async () => {
    const outer = vi.fn<(open: boolean) => void>();
    render(
      <Disclosure title="Outer" defaultOpen onOpenChange={outer}>
        <Disclosure title="Inner">Body</Disclosure>
      </Disclosure>,
    );
    await userEvent.click(screen.getByText("Inner"));
    await toggled();
    expect(outer).not.toHaveBeenCalled();
  });

  it("names its title for a section that is labelled by it", () => {
    render(<Disclosure title="Plan" titleId="t1" meta="4 steps">Body</Disclosure>);
    expect(document.getElementById("t1")).toHaveTextContent(/^Plan$/);
  });

  it("can be a section of the page: a heading of the asked level that holds the title alone", () => {
    render(<Disclosure title="Plan" meta="4 steps" headingLevel={2}>Body</Disclosure>);
    const heading = screen.getByRole("heading", { level: 2, name: "Plan" });
    // HTML allows a heading in a summary as its child, not inside a span.
    expect(heading.parentElement?.tagName).toBe("SUMMARY");
  });
});
