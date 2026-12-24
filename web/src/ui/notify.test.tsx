// KIN-268: the toast never covers the focused field or a form's buttons.
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect, useRef, useState } from "react";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { Dialog } from "./Dialog";
import { NotifyProvider, PinnedNotice, useNotify } from "./notify";

const rect = (top: number, bottom: number) => ({ top, bottom, left: 0, right: 300, width: 300, height: bottom - top }) as DOMRect;

/** jsdom has no layout: the toast is at 560–600 on the bottom edge and at 80–120 on the top one; others by data-y. */
function layOut() {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    if (this.classList.contains("notices")) return (this as HTMLElement).dataset.edge === "top" ? rect(80, 120) : rect(560, 600);
    const y = Number((this as HTMLElement).dataset.y ?? 300);
    return rect(y, y + 40);
  });
}
afterEach(() => vi.restoreAllMocks());

function Page({ saveAt }: { saveAt: number }) {
  const notify = useNotify();
  return (
    <>
      <button type="button" data-y="300" onClick={() => notify("Saved.")}>
        Notify
      </button>
      <form aria-label="App">
        <label>
          App ID <input data-y="565" />
        </label>
        <button type="submit" data-y={saveAt}>
          Save
        </button>
      </form>
    </>
  );
}

const show = async (saveAt: number) => {
  layOut();
  await renderWithI18n(
    <NotifyProvider>
      <Page saveAt={saveAt} />
    </NotifyProvider>,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Notify" }));
  expect(await screen.findByText("Saved.")).toBeInTheDocument();
  return { user, toast: screen.getByRole("region", { name: /^Notifications/  }).querySelector("ol.notices") as HTMLElement };
};

describe("toast placement", () => {
  it("sits on the bottom edge when nothing needs the place", async () => {
    const { toast } = await show(400);
    expect(toast).toHaveAttribute("data-edge", "bottom");
  });

  it("moves to the top edge from a form's button", async () => {
    const { toast } = await show(570);
    expect(toast).toHaveAttribute("data-edge", "top");
  });

  it("moves away when a field under it takes the focus, even towards a button", async () => {
    const { toast } = await show(90);
    expect(toast).toHaveAttribute("data-edge", "bottom");
    act(() => screen.getByLabelText("App ID").focus());
    expect(toast).toHaveAttribute("data-edge", "top");
  });
});

describe("notices (KIN-270)", () => {
  const undo = vi.fn<() => void>();
  function Buttons() {
    const notify = useNotify();
    const n = useRef(0);
    return (
      <>
        <button type="button" onClick={() => notify(`Message ${++n.current}.`)}>
          Plain
        </button>
        <button type="button" onClick={() => notify("Same.")}>
          Same
        </button>
        <button type="button" onClick={() => notify("Card archived.", { action: { label: "Undo", run: undo } })}>
          Archive
        </button>
      </>
    );
  }
  const shown = () => [...document.querySelectorAll("ol.notices .notice-text")].map((x) => x.textContent);
  const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
  // In steps: a notice that starts to leave sets its next timer once React has drawn that.
  const wait = (ms: number) => {
    for (let i = 0; i < ms; i += 100) act(() => vi.advanceTimersByTime(100));
  };

  beforeEach(async () => {
    undo.mockClear();
    layOut();
    await renderWithI18n(
      <NotifyProvider>
        <Buttons />
      </NotifyProvider>,
    );
    vi.useFakeTimers();
  });
  afterEach(() => vi.useRealTimers());

  it("shows up to three at once; a fourth takes the place of the oldest", () => {
    for (let i = 0; i < 3; i++) press("Plain");
    expect(shown()).toEqual(["Message 1.", "Message 2.", "Message 3."]);
    press("Plain");
    expect(shown()).toEqual(["Message 2.", "Message 3.", "Message 4."]);
  });

  it("keeps a message with an action when it makes room", () => {
    press("Archive");
    for (let i = 0; i < 3; i++) press("Plain");
    expect(shown()).toEqual(["Card archived.", "Message 2.", "Message 3."]);
  });

  it("announces a repeated message again instead of stacking it", () => {
    press("Same");
    const first = screen.getByText("Same.");
    press("Same");
    expect(shown()).toEqual(["Same."]);
    expect(screen.getByText("Same.")).not.toBe(first); // a new node: screen readers read what is added
  });

  it("leaves after six seconds, one with an action after ten", () => {
    press("Plain");
    press("Archive");
    wait(6500);
    expect(shown()).toEqual(["Card archived."]);
    wait(4000);
    expect(shown()).toEqual([]);
  });

  it("runs the action once, leaves, and gives the focus back", () => {
    const opener = screen.getByRole("button", { name: "Archive" });
    opener.focus();
    press("Archive");
    const button = screen.getByRole("button", { name: "Undo" });
    act(() => button.focus());
    fireEvent.click(button);
    expect(undo).toHaveBeenCalledTimes(1);
    expect(shown()).toEqual([]);
    expect(opener).toHaveFocus();
  });

  it("waits while the focus is in it", () => {
    press("Archive");
    act(() => screen.getByRole("button", { name: "Undo" }).focus());
    wait(60_000);
    expect(shown()).toEqual(["Card archived."]);
    act(() => screen.getByRole("button", { name: "Plain" }).focus());
    wait(10_500);
    expect(shown()).toEqual([]);
  });

  it("waits while the pointer is over it, and goes on with the time that was left", () => {
    press("Plain");
    wait(5000);
    const at = (clientY: number) => fireEvent(document, new MouseEvent("pointermove", { bubbles: true, clientX: 10, clientY }));
    at(580); // the notice is at 560–600
    wait(60_000);
    expect(shown()).toEqual(["Message 1."]);
    at(100);
    wait(500);
    expect(shown()).toEqual(["Message 1."]);
    wait(1000);
    expect(shown()).toEqual([]);
  });
});

describe("notices, KIN-447", () => {
  // The chunk is fetched on the first notice; a loaded machine must not make the first test pay for it.
  beforeAll(async () => {
    await import("./NoticeToasts");
  });
  function One() {
    const notify = useNotify();
    return (
      <>
        <button type="button" onClick={() => notify("Saved.")}>
          Plain
        </button>
        <button type="button" onClick={() => notify("Archived.", { action: { label: "Undo", run: () => {} } })}>
          Archive
        </button>
      </>
    );
  }

  it("mounts no region while there is nothing to show, and one landmark when there is", async () => {
    await renderWithI18n(
      <NotifyProvider>
        <One />
      </NotifyProvider>,
    );
    expect(screen.queryByRole("region", { name: /^Notifications/ })).toBeNull();
    await userEvent.setup().click(screen.getByRole("button", { name: "Plain" }));
    await screen.findByText("Saved.");
    expect(screen.getAllByRole("region", { name: /^Notifications/ })).toHaveLength(1);
  });

  it("makes a notice a Tab stop only when it has an action", async () => {
    await renderWithI18n(
      <NotifyProvider>
        <One />
      </NotifyProvider>,
    );
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Plain" }));
    expect((await screen.findByText("Saved.")).closest(".notice")).toHaveAttribute("tabindex", "-1");
    await user.click(screen.getByRole("button", { name: "Archive" }));
    expect((await screen.findByText("Archived.")).closest(".notice")).toHaveAttribute("tabindex", "0");
  });
});

describe("a notice that stays (KIN-574)", () => {
  function Say() {
    const notify = useNotify();
    return <button type="button" onClick={() => notify("Saved.", { action: { label: "Undo", run: () => {} } })}>Say</button>;
  }

  it("stands in one stack with the others, so neither hides the other", async () => {
    await renderWithI18n(
      <PinnedNotice value="stale">
        <NotifyProvider>
          <Say />
        </NotifyProvider>
      </PinnedNotice>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Say" }));
    const undo = await screen.findByRole("button", { name: "Undo" });
    expect(document.querySelectorAll(".notices")).toHaveLength(1);
    expect(undo.closest(".notices")).toContainElement(await screen.findByText("This may be out of date"));
  });

  let set: (next: { old: boolean; open?: boolean }) => void;
  function Screen(initial: { old: boolean; open?: boolean }) {
    const [{ old, open }, change] = useState(initial);
    useEffect(() => {
      set = (next) => act(() => change(next));
    }, []);
    return (
      <PinnedNotice value={old && "stale"}>
        <NotifyProvider>
          <h1 className="page-heading" tabIndex={-1}>
            Page
          </h1>
          <Say />
          {open && (
            <Dialog title="Form" onClose={() => {}}>
              <input aria-label="Name" />
            </Dialog>
          )}
        </NotifyProvider>
      </PinnedNotice>
    );
  }

  it("reaches Dismiss with Tab while another notice is shown", async () => {
    await renderWithI18n(<Screen old />);
    await userEvent.click(screen.getByRole("button", { name: "Say" }));
    await screen.findByRole("button", { name: "Undo" });
    act(() => screen.getByRole("button", { name: "Refresh" }).focus());
    await userEvent.tab();
    expect(screen.getByRole("button", { name: "Dismiss" })).toHaveFocus();
    await userEvent.tab({ shift: true });
    expect(screen.getByRole("button", { name: "Refresh" })).toHaveFocus();
  });

  it("keeps the focus in the dialog when it leaves from under it", async () => {
    await renderWithI18n(<Screen old open />);
    const refresh = await screen.findByRole("button", { name: "Dismiss" });
    act(() => refresh.focus());
    set({ old: false, open: true });
    expect(screen.getByRole("dialog")).toHaveFocus();
  });

  it("is announced once, not again in each dialog", async () => {
    const said = () => screen.getByText("This may be out of date");
    await renderWithI18n(<Screen old />);
    await screen.findByRole("button", { name: "Dismiss" });
    expect(said()).not.toHaveAttribute("aria-live", "off");
    set({ old: true, open: true });
    await waitFor(() => expect(said().closest("dialog")).not.toBeNull());
    await waitFor(() => expect(said()).toHaveAttribute("aria-live", "off"));
    set({ old: false });
    await waitFor(() => expect(screen.queryByText("This may be out of date")).not.toBeInTheDocument());
    await new Promise((r) => setTimeout(r, 5));
    set({ old: true }); // a new episode is said
    await screen.findByRole("button", { name: "Dismiss" });
    await waitFor(() => expect(said()).not.toHaveAttribute("aria-live", "off"));
  });
});
