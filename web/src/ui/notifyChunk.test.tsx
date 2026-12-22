// KIN-447: the notices load as a chunk of their own; when it cannot be fetched the app stays, only the notices are lost.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";

vi.mock("./NoticeToasts", () => {
  throw new Error("Failed to fetch dynamically imported module");
});
const { NotifyProvider, useNotify } = await import("./notify");

function Page() {
  const notify = useNotify();
  return (
    <button type="button" onClick={() => notify("Saved.")}>
      Notify
    </button>
  );
}

describe("notices without their chunk", () => {
  it("renders nothing for them and leaves the page standing", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    await renderWithI18n(
      <NotifyProvider>
        <Page />
      </NotifyProvider>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: "Notify" }));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.getByRole("button", { name: "Notify" })).toBeInTheDocument();
    expect(screen.queryByText("Saved.")).toBeNull();
    error.mockRestore();
  });
});
