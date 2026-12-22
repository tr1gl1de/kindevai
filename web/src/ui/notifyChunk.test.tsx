// KIN-574: the notices' chunk fails once: the next notices ask for it again, a few times and no more.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { NotifyProvider, useNotify } from "./notify";

const load = vi.hoisted(() => ({ down: true }));
// A chunk that cannot be had, as React sees it: the render throws.
vi.mock("./NoticeToasts", async (original) => {
  const real = await original<typeof import("./NoticeToasts")>();
  return {
    default: (props: Parameters<typeof real.default>[0]) => {
      if (load.down) throw new Error("chunk");
      return <real.default {...props} />;
    },
  };
});

function Say() {
  const notify = useNotify();
  return <button type="button" onClick={() => notify("Saved.")}>Say</button>;
}

describe("after the notices' chunk failed", () => {
  it("shows the next notices once it loads", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    await renderWithI18n(
      <NotifyProvider>
        <Say />
      </NotifyProvider>,
    );
    await userEvent.click(screen.getByRole("button", { name: "Say" }));
    await new Promise((r) => setTimeout(r, 100));
    expect(screen.queryByText(/Saved/)).not.toBeInTheDocument();
    load.down = false;
    await userEvent.click(screen.getByRole("button", { name: "Say" }));
    expect((await screen.findAllByText(/Saved/)).length).toBeGreaterThan(0);
  });
});
