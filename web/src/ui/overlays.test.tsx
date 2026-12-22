// KIN-432: the floating layers on Radix: a tooltip at the pointer and the focus, a non-modal popover, both usable inside
// a modal dialog and without inline <style> elements (the CSP refuses them).
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it, onTestFinished, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Button } from "./Button";
import { Dialog } from "./Dialog";
import { Menu } from "./Menu";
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

  it("waits a moment at the pointer, and right after one hint closed shows the next at once (KIN-432 review)", async () => {
    const user = userEvent.setup();
    await renderWithI18n(
      <>
        <Tooltip text="Reads the list again">
          <Button>Refresh</Button>
        </Tooltip>
        <Tooltip text="Copies the link">
          <Button>Copy</Button>
        </Tooltip>
      </>,
    );
    // A minute after any earlier test's hint closed: the clock the tooltips read stands still from here.
    const now = vi.spyOn(performance, "now").mockReturnValue(performance.now() + 60_000);
    onTestFinished(() => now.mockRestore());
    await user.hover(screen.getByRole("button", { name: "Copy" }));
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument(); // the first hint waits
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Copies the link");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument();
    await user.hover(screen.getByRole("button", { name: "Refresh" }));
    expect(screen.getByRole("tooltip")).toHaveTextContent("Reads the list again"); // the next one does not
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

describe("Radix wrappers", () => {
  // A modal Radix layer locks scrolling with an inline <style> (react-remove-scroll-bar), which the CSP refuses; modal
  // questions are the native <dialog> (ui/Dialog). No wrapper may turn modal on or let a caller do it.
  const sources = readdirSync("src", { recursive: true, encoding: "utf8" })
    .filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f))
    .map((f) => ({ file: f, code: readFileSync(join("src", f), "utf8") }))
    .filter(({ code }) => code.includes("@radix-ui/"));
  const code = (text: string) => text.replace(/\/\*[\s\S]*?\*\//g, "").replace(/\/\/.*$/gm, "");

  it("are found", () => expect(sources.map((s) => s.file).sort()).toEqual(["ui/Choice.tsx", "ui/Menu.tsx", "ui/NoticeToasts.tsx", "ui/Popover.tsx", "ui/Tabs.tsx", "ui/Tooltip.tsx"]));

  // KIN-434: Radix Select always locks scrolling the same way, modal or not; ui/Select stays the native <select>.
  it.each(["react-dialog", "react-alert-dialog", "react-select"])("never use @radix-ui/%s", (pkg) => {
    expect(sources.filter((s) => s.code.includes(`@radix-ui/${pkg}`)).map((s) => s.file)).toEqual([]);
  });

  it("never expose or turn on modal", () => {
    const modal = sources.flatMap(({ file, code: text }) =>
      [...code(text).matchAll(/\bmodal\b[^\n]{0,12}/g)].map((m) => m[0]).filter((m) => !/^modal=\{false\}/.test(m)).map((m) => `${file}: ${m}`),
    );
    expect(modal).toEqual([]);
    // The dropdown menu is modal unless told otherwise.
    expect(sources.find((s) => s.file === "ui/Menu.tsx")!.code).toContain("modal={false}");
  });
});

// KIN-573: a floating layer leaves the block that sets the density (it is portalled), so it takes the density with it.
// The tokens of compact density are refused on touch and in the Mini App by their media query and :not([data-tg])
// (styles/tokens.css), so a layer there keeps the 44 px targets.
describe("the density of a floating layer", () => {
  const layers = [
    ["menu", <Menu key="m" label="More" items={[{ id: "a", label: "Rename", onSelect: () => {} }]} />, "More", "menu"],
    ["popover", <Popover key="p" label="Details" trigger={<Button>Details</Button>}>text</Popover>, "Details", "dialog"],
    ["tooltip", <Tooltip key="t" text="A hint"><Button>Copy</Button></Tooltip>, "Copy", "tooltip"],
  ] as const;

  it.each(layers)("%s opened from a compact block carries it", async (kind, layer, trigger, role) => {
    const user = userEvent.setup();
    await renderWithI18n(<div data-density="compact">{layer}</div>);
    if (kind === "tooltip") await user.tab();
    else await user.click(screen.getByRole("button", { name: trigger }));
    const found = await screen.findByRole(role);
    expect(found.closest("[data-density]")).toHaveAttribute("data-density", "compact");
  });

  it.each(layers)("%s opened outside any such block carries none", async (kind, layer, trigger, role) => {
    const user = userEvent.setup();
    await renderWithI18n(<div>{layer}</div>);
    if (kind === "tooltip") await user.tab();
    else await user.click(screen.getByRole("button", { name: trigger }));
    expect((await screen.findByRole(role)).closest("[data-density]")).toBeNull();
  });
});
