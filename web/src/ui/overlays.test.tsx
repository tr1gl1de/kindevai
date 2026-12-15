// KIN-432: the floating layers on Radix: a tooltip at the pointer and the focus, a non-modal popover, both usable inside
// a modal dialog and without inline <style> elements (the CSP refuses them).
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Button } from "./Button";
import { Dialog } from "./Dialog";
import { Popover } from "./Popover";
import { Tooltip } from "./Tooltip";

const styles = () => document.querySelectorAll("style").length;

describe("Tooltip", () => {
  it("shows at the keyboard focus as the control's description, and Escape hides it", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(
      <Tooltip text="Copies the link to the clipboard">
        <Button>Copy link</Button>
      </Tooltip>,
    );
    const button = screen.getByRole("button", { name: "Copy link" });
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
    const before = styles();
    await user.tab();
    expect(button).toHaveFocus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Copies the link to the clipboard");
    expect(button).toHaveAccessibleName("Copy link"); // adds to the name, never replaces it
    expect(button).toHaveAccessibleDescription("Copies the link to the clipboard");
    expect(styles()).toBe(before);
    await expectAccessible(container);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
    expect(button).toHaveFocus();
  });

  it("opens inside the dialog its control is in", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn<() => void>();
    await renderWithI18n(
      <Dialog title="Share" onClose={onClose}>
        <Tooltip text="Copies the link">
          <Button>Copy</Button>
        </Tooltip>
      </Dialog>,
    );
    screen.getByRole("button", { name: "Copy" }).focus();
    await user.keyboard("{Shift>}{Tab}{/Shift}{Tab}"); // a keyboard focus, not a programmatic one
    const tip = await screen.findByRole("tooltip");
    expect(tip.closest("dialog")).toBe(screen.getByRole("dialog", { name: "Share" }));
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled(); // Escape hid only the tooltip
  });
});

describe("Popover", () => {
  const setup = async (inDialog = false) => {
    const user = userEvent.setup();
    const onClose = vi.fn<() => void>();
    const popover = (
      <Popover label="Columns" trigger={<Button>Columns</Button>}>
        <Button>Show all</Button>
      </Popover>
    );
    const utils = await renderWithI18n(
      inDialog ? (
        <Dialog title="Table" onClose={onClose}>
          {popover}
        </Dialog>
      ) : (
        <>
          {popover}
          <Button>Elsewhere</Button>
        </>
      ),
    );
    return { ...utils, user, onClose };
  };

  it("opens from its button with the focus inside, and Escape closes it back on the button", async () => {
    const { container, user } = await setup();
    const trigger = screen.getByRole("button", { name: "Columns" });
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    const before = styles();
    await user.click(trigger);
    const panel = screen.getByRole("dialog", { name: "Columns" });
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("button", { name: "Show all" })).toHaveFocus();
    expect(styles()).toBe(before);
    await expectAccessible(container);
    await user.keyboard("{Escape}");
    expect(panel).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("closes on a click outside and leaves the focus where the user put it", async () => {
    const { user } = await setup();
    await user.click(screen.getByRole("button", { name: "Columns" }));
    expect(screen.getByRole("dialog", { name: "Columns" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Elsewhere" }));
    expect(screen.queryByRole("dialog", { name: "Columns" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Elsewhere" })).toHaveFocus();
  });

  it("opens inside the dialog it is in, and Escape closes only the popover", async () => {
    const { user, onClose } = await setup(true);
    await user.click(screen.getByRole("button", { name: "Columns" }));
    const panel = screen.getByRole("dialog", { name: "Columns" });
    expect(panel.closest("dialog")).toBe(screen.getByRole("dialog", { name: "Table" }));
    await user.keyboard("{Escape}");
    expect(panel).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Columns" })).toHaveFocus();
  });
});
