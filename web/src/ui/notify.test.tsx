// KIN-268: the toast never covers the focused field or a form's buttons.
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { NotifyProvider, useNotify } from "./notify";

const rect = (top: number, bottom: number) => ({ top, bottom, left: 0, right: 300, width: 300, height: bottom - top }) as DOMRect;

/** jsdom has no layout: the toast is at 560–600 on the bottom edge and at 80–120 on the top one; others by data-y. */
function layOut() {
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    if (this.classList.contains("notice")) return (this as HTMLElement).dataset.edge === "top" ? rect(80, 120) : rect(560, 600);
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
  const toast = await screen.findByText("Saved.");
  return { user, toast };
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
