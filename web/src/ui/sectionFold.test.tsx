// KIN-643: the block of a page that folds: its title is the button, its summary says whether it is worth opening, and
// the choice is remembered in this browser.
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Section } from "./Card";
import { EmptyState } from "./feedback";

const toggle = () => screen.getByRole("button", { name: "Events" });
const open = () => toggle().getAttribute("aria-expanded") === "true";

beforeEach(() => window.localStorage.clear());
afterEach(() => vi.restoreAllMocks());

describe("Section with fold", () => {
  it("is shut at first: a heading that is a button, with the summary beside it and the body out of reach", () => {
    render(
      <Section title="Events" fold={{ summary: "3 events" }} actions={<a href="/x">All</a>}>
        <a href="/y">Inside</a>
      </Section>,
    );
    const heading = screen.getByRole("heading", { level: 2, name: "Events" });
    expect(heading).toContainElement(toggle());
    expect(open()).toBe(false);
    expect(toggle()).toHaveAccessibleDescription("3 events");
    const body = document.getElementById(toggle().getAttribute("aria-controls")!)!;
    expect(body).toHaveTextContent("Inside");
    expect(body).toHaveAttribute("hidden");
    expect(screen.queryByRole("link", { name: "Inside" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "All" })).not.toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Events" })).toBeInTheDocument();
  });

  it("opens and shuts with the keyboard; its actions come with the body", async () => {
    const user = userEvent.setup();
    render(
      <Section title="Events" fold={{}} actions={<a href="/x">All</a>}>
        <a href="/y">Inside</a>
      </Section>,
    );
    await user.tab();
    expect(toggle()).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(open()).toBe(true);
    expect(screen.getByRole("link", { name: "All" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Inside" })).toBeInTheDocument();
    await user.keyboard(" ");
    expect(open()).toBe(false);
  });

  it("says its summary only while shut: open, the body says it", async () => {
    render(<Section title="Events" fold={{ summary: "3 events" }}>x</Section>);
    await userEvent.click(toggle());
    expect(screen.queryByText("3 events")).not.toBeInTheDocument();
    expect(toggle()).not.toHaveAttribute("aria-describedby");
  });

  it("holds an empty state, told by the summary before it is opened", async () => {
    render(
      <Section title="Events" fold={{ summary: "None" }}>
        <EmptyState title="Nothing happened" mood="none" level={3} />
      </Section>,
    );
    expect(toggle()).toHaveAccessibleDescription("None");
    expect(screen.queryByRole("heading", { name: "Nothing happened" })).not.toBeInTheDocument();
    await userEvent.click(toggle());
    expect(screen.getByRole("heading", { level: 3, name: "Nothing happened" })).toBeInTheDocument();
  });

  it("remembers the choice and shows it from the first paint", async () => {
    const view = () => (
      <Section title="Events" fold={{ rememberAs: "a.b" }}>
        x
      </Section>
    );
    const first = render(view());
    await userEvent.click(toggle());
    first.unmount();
    render(view());
    expect(open()).toBe(true);
    await userEvent.click(toggle());
    expect(window.localStorage.getItem("kindevai.section.a.b")).toBe("closed");
  });

  it("takes a broken stored value for no choice, and works without storage", async () => {
    window.localStorage.setItem("kindevai.section.a.b", "{oops");
    const first = render(<Section title="Events" fold={{ rememberAs: "a.b", defaultOpen: true }}>x</Section>);
    expect(open()).toBe(true);
    first.unmount();
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    render(<Section title="Events" fold={{ rememberAs: "a.b" }}>x</Section>);
    expect(open()).toBe(false);
    await userEvent.click(toggle());
    expect(open()).toBe(true);
  });

  it("opens when something needs a look, stays open afterwards, and obeys a stored choice", () => {
    const view = (attention: boolean, rememberAs?: string) => (
      <Section title="Events" fold={{ defaultOpen: attention, rememberAs }}>
        x
      </Section>
    );
    const first = render(view(false));
    expect(open()).toBe(false);
    first.rerender(view(true));
    expect(open()).toBe(true);
    first.rerender(view(false));
    expect(open()).toBe(true); // never shut under the reader
    first.unmount();
    window.localStorage.setItem("kindevai.section.a.b", "closed");
    render(view(true, "a.b"));
    expect(open()).toBe(false);
  });

  it("opens for a problem even after it was shut, keeps the choice, and can be shut for this view", async () => {
    window.localStorage.setItem("kindevai.section.a.b", "closed");
    const view = (problem: boolean) => (
      <Section title="Events" fold={{ rememberAs: "a.b", defaultOpen: problem, problem }}>
        x
      </Section>
    );
    const first = render(view(false));
    expect(open()).toBe(false);
    first.rerender(view(true));
    expect(open()).toBe(true); // a problem that arrives opens it
    expect(window.localStorage.getItem("kindevai.section.a.b")).toBe("closed"); // the choice is not overwritten
    first.rerender(view(false));
    expect(open()).toBe(true); // never shut under the reader
    first.unmount();
    const second = render(view(true));
    expect(open()).toBe(true); // and from the first paint
    await userEvent.click(toggle());
    expect(open()).toBe(false);
    second.rerender(view(true));
    expect(open()).toBe(false); // the same problem does not undo the person's tap
    second.unmount();
    render(view(false));
    expect(open()).toBe(false);
  });
});
