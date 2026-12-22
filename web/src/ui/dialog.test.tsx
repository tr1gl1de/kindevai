// KIN-270: one modal on the native <dialog>: the browser keeps the focus inside and the page inert (checked in a real
// browser by e2e/ui-components.e2e.ts); here: what the component itself promises.
import { act, createEvent, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
import { describe, expect, it, onTestFinished, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { ConfirmDialog } from "./ConfirmDialog";
import { Dialog } from "./Dialog";
import { NotifyProvider, useNotify } from "./notify";

function Page({ onClose, withField = false }: { onClose?: () => void; withField?: boolean }) {
  const [open, setOpen] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const notify = useNotify();
  const close = () => {
    onClose?.();
    setOpen(false);
  };
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Open
      </button>
      {open && (
        <Dialog title="Rename" onClose={close} initialFocus={withField ? field : undefined}>
          <label>
            Name <input ref={field} />
          </label>
          <input type="file" aria-label="Picture" />
          <button type="button" onClick={() => notify("Copied.")}>
            Copy
          </button>
          <button
            type="button"
            onClick={() => {
              notify("Saved.");
              close();
            }}
          >
            Save
          </button>
        </Dialog>
      )}
    </>
  );
}
const show = async (props = {}) => {
  const view = await renderWithI18n(
    <NotifyProvider>
      <Page {...props} />
    </NotifyProvider>,
  );
  const user = userEvent.setup();
  const opener = screen.getByRole("button", { name: "Open" });
  await user.click(opener);
  return { ...view, user, opener };
};

describe("Dialog density (KIN-489)", () => {
  it("takes the density of the section it was opened from, as the portal leaves that section", async () => {
    await renderWithI18n(
      <div data-density="compact">
        <Page />
      </div>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: "Open" }));
    expect(screen.getByRole("dialog", { name: "Rename" })).toHaveAttribute("data-density", "compact");
  });

  it("takes the page's density when nothing in it had the focus (opened by a route)", async () => {
    function Routed() {
      return (
        <div data-density="compact">
          <Dialog title="New task" onClose={() => {}}>
            <p>Form</p>
          </Dialog>
        </div>
      );
    }
    await renderWithI18n(<Routed />);
    expect(screen.getByRole("dialog", { name: "New task" })).toHaveAttribute("data-density", "compact");
  });

  it("keeps the comfortable default when opened outside a density section", async () => {
    await show();
    expect(screen.getByRole("dialog", { name: "Rename" })).not.toHaveAttribute("data-density");
  });

  it("passes the density on to a dialog opened from a dialog", async () => {
    function Inner() {
      const [asking, setAsking] = useState(false);
      return (
        <Dialog title="File" onClose={() => {}}>
          <button type="button" onClick={() => setAsking(true)}>
            Delete
          </button>
          {asking && <ConfirmDialog title="Delete it?" text="Sure." confirmLabel="Delete file" cancelLabel="Keep" onConfirm={() => {}} onCancel={() => setAsking(false)} />}
        </Dialog>
      );
    }
    function Outer() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setOpen(true)}>
            Open
          </button>
          {open && <Inner />}
        </>
      );
    }
    await renderWithI18n(
      <div data-density="compact">
        <Outer />
      </div>,
    );
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Open" }));
    await user.click(screen.getByRole("button", { name: "Delete" }));
    expect(screen.getByRole("alertdialog", { name: "Delete it?" })).toHaveAttribute("data-density", "compact");
  });
});

describe("Dialog", () => {
  it("is a native modal named by its title, with the focus on the title", async () => {
    const modal = vi.spyOn(HTMLDialogElement.prototype, "showModal");
    await show();
    const dialog = screen.getByRole("dialog", { name: "Rename" });
    expect(dialog).toBeInstanceOf(HTMLDialogElement);
    expect(dialog).toHaveAttribute("open");
    expect(modal).toHaveBeenCalled();
    expect(screen.getByRole("heading", { name: "Rename" })).toHaveFocus();
    await expectAccessible(document.body);
    modal.mockRestore();
  });

  it("starts the focus where it is told to", async () => {
    await show({ withField: true });
    expect(screen.getByLabelText("Name")).toHaveFocus();
  });

  it("closes with Escape and gives the focus back", async () => {
    const onClose = vi.fn<() => void>();
    const { user, opener } = await show({ onClose });
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  it("stays open when a file picker inside it is cancelled", async () => {
    const onClose = vi.fn<() => void>();
    await show({ onClose });
    const picker = screen.getByLabelText("Picture");
    fireEvent(picker, createEvent("cancel", picker, { bubbles: true }));
    expect(onClose).not.toHaveBeenCalled();
  });

  it("reports a close the browser made itself", async () => {
    const onClose = vi.fn<() => void>();
    await show({ onClose });
    // Chrome closes a dialog on the second Escape in a row without asking (no cancel event).
    await act(async () => {
      screen.getByRole<HTMLDialogElement>("dialog").close();
      await Promise.resolve();
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("shows messages inside itself, and on the page once it is closed", async () => {
    const { user } = await show();
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(dialog.querySelector("ol.notices")).toHaveTextContent("Copied."));
    // KIN-447: the page is inert behind the modal, so the announcement lives in the dialog too (Radix sends it to <body> by default).
    await waitFor(() => expect(dialog.querySelector("[role=status][aria-live=polite]")).toHaveTextContent("Copied."));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(document.querySelector("ol.notices")).toHaveTextContent("Saved."));
    expect(document.body.querySelector(":scope > [role=status]")).toBeNull();
  });
});

describe("a confirmation over a dialog", () => {
  function Nested() {
    const [asking, setAsking] = useState(false);
    return (
      <Dialog title="File" onClose={() => {}}>
        <button type="button" onClick={() => setAsking(true)}>
          Delete
        </button>
        {asking && (
          <ConfirmDialog title="Delete it?" text="It cannot be undone." confirmLabel="Delete file" cancelLabel="Keep"
            onConfirm={() => {}} onCancel={() => setAsking(false)} />
        )}
      </Dialog>
    );
  }

  it("takes Escape for itself and returns the focus into the dialog below", async () => {
    await renderWithI18n(<Nested />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = screen.getByRole("alertdialog", { name: "Delete it?" });
    expect(confirm).toHaveAccessibleDescription("It cannot be undone.");
    expect(within(confirm).getByRole("button", { name: "Keep" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "File" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toHaveFocus();
  });

  it("returns the focus past a dialog that closed together with the one on it (KIN-315)", async () => {
    function Stack() {
      const [open, setOpen] = useState(0);
      return (
        <>
          <h1 className="page-heading" tabIndex={-1}>
            Page
          </h1>
          <button type="button" onClick={() => setOpen(1)}>Change</button>
          {open > 0 && (
            <Dialog title="Form" onClose={() => setOpen(0)}>
              <button type="button" onClick={() => setOpen(2)}>Save</button>
            </Dialog>
          )}
          {open > 1 && (
            <Dialog title="Is it you?" onClose={() => setOpen(1)}>
              <button type="button" onClick={() => setOpen(0)}>Yes</button>
            </Dialog>
          )}
        </>
      );
    }
    await renderWithI18n(
      <NotifyProvider>
        <Stack />
      </NotifyProvider>,
    );
    const user = userEvent.setup();
    for (const name of ["Change", "Save", "Yes"]) await user.click(screen.getByRole("button", { name }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Change" })).toHaveFocus();
  });

  it("closes on Escape with a notice showing, and the notice stays (KIN-447)", async () => {
    const { user } = await show();
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(dialog.querySelector("ol.notices")).toHaveTextContent("Copied."));
    await user.keyboard("{Escape}");
    expect(dialog).not.toBeInTheDocument();
    await waitFor(() => expect(document.querySelector("ol.notices")).toHaveTextContent("Copied."));
  });
});

// KIN-573: the body scrolls between the title and the buttons; the dialog says when more is below, and the stylesheet draws
// the foot's edge above the content (jsdom has no layout: the sizes are set here, the look is checked in a browser).
describe("a dialog that scrolls", () => {
  const sizes = (el: Element, scrollHeight: number, clientHeight: number) =>
    Object.defineProperties(el, { scrollHeight: { value: scrollHeight, configurable: true }, clientHeight: { value: clientHeight, configurable: true } });

  it("is marked while more is below, not at the end, and lets go of its observers", async () => {
    const disconnected = vi.spyOn(MutationObserver.prototype, "disconnect");
    const resized = vi.spyOn(window.ResizeObserver.prototype, "disconnect");
    onTestFinished(() => void vi.restoreAllMocks());
    const { unmount } = await renderWithI18n(
      <Dialog title="New task" onClose={() => {}} footer={<button type="button">Create</button>}>
        <p>text</p>
      </Dialog>,
    );
    const dialog = screen.getByRole("dialog");
    const body = dialog.querySelector(".dialog-body")!;
    expect(dialog).not.toHaveAttribute("data-more");

    sizes(body, 500, 200);
    fireEvent.scroll(body);
    expect(dialog).toHaveAttribute("data-more");

    body.scrollTop = 300;
    fireEvent.scroll(body);
    expect(dialog).not.toHaveAttribute("data-more");

    disconnected.mockClear();
    resized.mockClear();
    unmount();
    expect(disconnected).toHaveBeenCalled();
    expect(resized).toHaveBeenCalled();
  });

  it("notices content that arrives after it opened", async () => {
    const user = userEvent.setup();
    function Loading() {
      const [ready, setReady] = useState(false);
      return (
        <Dialog title="Preview" onClose={() => {}}>
          <button type="button" onClick={() => setReady(true)}>Load</button>
          {ready && <p>a long file</p>}
        </Dialog>
      );
    }
    await renderWithI18n(<Loading />);
    const dialog = screen.getByRole("dialog");
    sizes(dialog.querySelector(".dialog-body")!, 500, 200);
    await user.click(screen.getByRole("button", { name: "Load" }));
    await waitFor(() => expect(dialog).toHaveAttribute("data-more"));
  });
});
