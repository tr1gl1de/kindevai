// KIN-272: what moves, what does not, and nothing at all with reduced motion. Times, clicks during a transition and the
// rest that needs a browser: e2e/motion.e2e.ts.
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StrictMode, useState } from "react";
import { Link, MemoryRouter, useLocation } from "react-router";
import { afterEach, describe, expect, it } from "vitest";
import { baseCss } from "../../test/baseCss";
import { stubMotion } from "../../test/motion";
import { renderWithI18n } from "../../test/render";
import { Dialog } from "../Dialog";
import { Tabs } from "../Tabs";
import { DURATION, EASE } from "./motion";
import { PageMotion } from "./PageMotion";
import { useListMotion } from "./useListMotion";

let motion: ReturnType<typeof stubMotion> | undefined;
const stub = (options?: { reduced: boolean }) => (motion = stubMotion(options));
afterEach(() => {
  motion?.restore();
  motion = undefined;
});

it("uses the numbers of the stylesheet's tokens", () => {
  const css = baseCss();
  for (const [name, ms] of Object.entries(DURATION)) expect(css).toContain(`--motion-${name}: ${ms}ms;`);
  for (const [name, curve] of Object.entries(EASE)) expect(css).toContain(`--ease-${name}: ${curve};`);
});

describe("page change", () => {
  function Shell() {
    const { pathname } = useLocation();
    return (
      <PageMotion id={pathname}>
        <h1>{pathname}</h1>
        <Link to="/b">b</Link>
      </PageMotion>
    );
  }
  const show = () =>
    renderWithI18n(
      <MemoryRouter initialEntries={["/a"]}>
        <Shell />
      </MemoryRouter>,
    );

  it("fades the new page in within 180 ms, not the first one", async () => {
    const { played } = stub();
    await show();
    expect(played).toEqual([]);
    await userEvent.setup().click(screen.getByRole("link", { name: "b" }));
    expect(played).toHaveLength(1);
    expect(played[0]!.el).toContainElement(screen.getByRole("heading", { name: "/b" }));
    expect(played[0]).toMatchObject({ from: { opacity: 0 }, to: { opacity: 1 }, options: { duration: 180 } });
    expect(Object.keys(played[0]!.from)).toEqual(["opacity"]);
  });

  it("changes at once with reduced motion", async () => {
    const { played } = stub({ reduced: true });
    await show();
    await userEvent.setup().click(screen.getByRole("link", { name: "b" }));
    expect(screen.getByRole("heading", { name: "/b" })).toBeInTheDocument();
    expect(played).toEqual([]);
  });

  it("changes at once in a browser without the Web Animations API", async () => {
    await show();
    await userEvent.setup().click(screen.getByRole("link", { name: "b" }));
    expect(screen.getByRole("heading", { name: "/b" })).toBeInTheDocument();
  });
});

describe("tabs", () => {
  const show = () =>
    renderWithI18n(<Tabs label="Project" tabs={["One", "Two", "Three"].map((x) => ({ id: x, label: x, content: <p>{`${x} text`}</p> }))} />);

  it("move the new panel 8 px in from the side of its tab, in 120 ms", async () => {
    const { played } = stub();
    await show();
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Three" }));
    await user.click(screen.getByRole("tab", { name: "Two" }));
    expect(played.map((p) => p.from)).toEqual([
      { opacity: 0, transform: "translateX(8px)" },
      { opacity: 0, transform: "translateX(-8px)" },
    ]);
    expect(played[0]!.el).toBe(screen.getByRole("tabpanel"));
    expect(played[0]).toMatchObject({ to: { opacity: 1, transform: "none" }, options: { duration: 120 } });
  });

  it("change at once with reduced motion", async () => {
    const { played } = stub({ reduced: true });
    await show();
    await userEvent.setup().click(screen.getByRole("tab", { name: "Two" }));
    expect(screen.getByText("Two text")).toBeInTheDocument();
    expect(played).toEqual([]);
  });
});

describe("list rows", () => {
  function List() {
    const [rows, setRows] = useState(["a", "b", "c"]);
    const rowMotion = useListMotion();
    const change = (next: string[], byUser: boolean) => {
      if (byUser) rowMotion.expectChange();
      setRows(next);
    };
    return (
      <>
        <ul ref={rowMotion.ref}>
          {rows.map((x) => (
            <li key={x}>{x}</li>
          ))}
        </ul>
        <button type="button" onClick={() => change(["b", "c"], true)}>Remove a</button>
        <button type="button" onClick={() => change(["d", "a", "b", "c"], true)}>Add d</button>
        <button type="button" onClick={() => change(["c", "a", "b"], true)}>Move c</button>
        <button type="button" onClick={() => change(["a", "b", "c"], true)}>Change nothing</button>
        <button type="button" onClick={() => change(["x", "y"], true)}>Other list</button>
        <button type="button" onClick={() => change(["c", "b"], false)}>Poll</button>
        <button type="button" onClick={() => rowMotion.expectChange(Promise.reject(new Error("refused")))}>Refused</button>
        <button type="button" onClick={() => change([], false)}>Clear</button>
      </>
    );
  }
  /** jsdom has no layout: rows of 40 px under each other, in a list at 100 px. */
  function layOut() {
    const top = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetTop")!;
    Object.defineProperty(HTMLElement.prototype, "offsetTop", {
      configurable: true,
      get(this: HTMLElement) {
        return this.matches("li") ? 100 + 40 * [...this.parentElement!.children].indexOf(this) : 100;
      },
    });
    return () => Object.defineProperty(HTMLElement.prototype, "offsetTop", top);
  }
  const run = async (button: string, options?: { reduced: boolean }) => {
    const { played } = stub(options);
    const restore = layOut();
    try {
      await renderWithI18n(<List />);
      const user = userEvent.setup();
      for (const name of button.split(", ")) await user.click(screen.getByRole("button", { name }));
    } finally {
      restore();
    }
    return played.map((p) => [p.el.textContent, p.from.transform ?? `opacity ${String(p.from.opacity)}`, p.options.duration]);
  };

  it("slide to their new places after the user removed one", async () => {
    expect(await run("Remove a")).toEqual([["b", "translate(0px, 40px)", 180], ["c", "translate(0px, 40px)", 180]]);
  });

  it("make room for one the user added, which fades in", async () => {
    expect(await run("Add d")).toEqual([
      ["d", "opacity 0", 180],
      ["a", "translate(0px, -40px)", 180],
      ["b", "translate(0px, -40px)", 180],
      ["c", "translate(0px, -40px)", 180],
    ]);
  });

  it("trade places when the user moved one", async () => {
    expect(await run("Move c")).toEqual([["c", "translate(0px, 80px)", 180], ["a", "translate(0px, -40px)", 180], ["b", "translate(0px, -40px)", 180]]);
  });

  it.each(["Poll", "Other list"])("stay still: %s", async (button) => {
    expect(await run(button)).toEqual([]);
  });

  it("wait for the change: an equal list in between is not it, and the next poll is still again", async () => {
    expect(await run("Change nothing, Remove a, Poll")).toHaveLength(2);
  });

  it("stay still when the server refused the change and others then change the list", async () => {
    expect(await run("Refused, Poll")).toEqual([]);
  });

  it("fade in when they are the first of an empty list", async () => {
    expect(await run("Clear, Other list")).toEqual([["x", "opacity 0", 180], ["y", "opacity 0", 180]]);
  });

  it("stay still with reduced motion", async () => {
    expect(await run("Remove a", { reduced: true })).toEqual([]);
  });
});

describe("a dialog that closes", () => {
  function Page({ still, children }: { still?: boolean; children?: React.ReactNode }) {
    const [open, setOpen] = useState(false);
    return (
      <>
        <button type="button" onClick={() => setOpen(true)}>Open</button>
        {open && (
          <Dialog title="Rename" still={still} onClose={() => setOpen(false)}>
            {children}
            <button type="button" onClick={() => setOpen(false)}>Done</button>
          </Dialog>
        )}
      </>
    );
  }
  const close = async (options?: { reduced: boolean }, props = {}) => {
    const m = stub(options);
    await renderWithI18n(<Page {...props} />);
    const user = userEvent.setup();
    const opener = screen.getByRole("button", { name: "Open" });
    await user.click(opener);
    await user.click(screen.getByRole("button", { name: "Done" }));
    return { ...m, user, opener };
  };
  const leaving = () => document.querySelector<HTMLDialogElement>("dialog[data-leaving]");

  it("gives the page back at once and fades out after that, out of reach", async () => {
    const { opener, leave } = await close();
    expect(opener).toHaveFocus();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(leaving()).toHaveAttribute("inert");
    expect(leaving()).toHaveAttribute("popover", "manual");
    await act(async () => leave());
    expect(document.querySelector("dialog")).toBeNull();
  });

  it("opens again while the last one is still leaving", async () => {
    const { user, opener, leave } = await close();
    await user.click(opener);
    await act(async () => leave());
    expect(screen.getByRole("dialog", { name: "Rename" })).toBeInTheDocument();
    expect(document.querySelectorAll("dialog")).toHaveLength(1);
  });

  it("stays open when React runs its effects twice", async () => {
    stub();
    await renderWithI18n(
      <StrictMode>
        <Page />
      </StrictMode>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: "Open" }));
    expect(screen.getByRole("dialog", { name: "Rename" })).toBeInTheDocument();
    expect(leaving()).toBeNull();
  });

  // What was in its fields must not stay in the page.
  it("is gone even if its animation never ends or the browser refuses to show it", async () => {
    const { user, opener } = await close();
    await waitFor(() => expect(document.querySelector("dialog")).toBeNull());
    HTMLElement.prototype.showPopover = () => {
      throw new DOMException("not allowed", "InvalidStateError");
    };
    await user.click(opener);
    await user.click(screen.getByRole("button", { name: "Done" }));
    expect(document.querySelector("dialog")).toBeNull();
  });

  it.each([
    ["with reduced motion", { reduced: true }, {}],
    ["when it must not move (step-up)", { reduced: false }, { still: true }],
    ["with a framed document, which would load again", { reduced: false }, { children: <iframe title="PDF" sandbox="" /> }],
  ])("is gone at once %s", async (_, options, props) => {
    await close(options, props);
    expect(document.querySelector("dialog")).toBeNull();
  });
});
