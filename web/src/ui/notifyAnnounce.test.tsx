// KIN-447: the first notice is announced after the lazy part is mounted (its own file: it needs real timers throughout).
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { renderWithI18n } from "../test/render";
import { NotifyProvider, useNotify } from "./notify";

function One() {
  const notify = useNotify();
  return (
    <button type="button" onClick={() => notify("Saved.")}>
      Plain
    </button>
  );
}

describe("the first notice", () => {
  it("announces the first notice after the lazy part has loaded", async () => {
    await renderWithI18n(
      <NotifyProvider>
        <One />
      </NotifyProvider>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: "Plain" }));
    // The announcer lives for a second only: poll fast.
    await waitFor(() => expect(document.querySelector("[role=status][aria-live=polite]")).toHaveTextContent("Saved."), { interval: 5, timeout: 3000 });
  });
});
