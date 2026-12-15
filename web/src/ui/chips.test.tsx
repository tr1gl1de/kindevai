// KIN-406: chips for paths and tools, folded after the first few.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Chip } from "./Chip";
import { warningIcon } from "./icons";
import { PathChips } from "./PathChips";

describe("PathChips", () => {
  const paths = ["a/**", "b/**", "c.go", "d.go", "e.go", "f.go"];

  it("folds after three and opens all of them in place", async () => {
    const { container } = await renderWithI18n(<PathChips items={paths} label="Files step api may change" />);
    const list = screen.getByRole("list", { name: "Files step api may change" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    const more = screen.getByRole("button", { name: "Show all 6" });
    expect(more).toHaveAttribute("aria-expanded", "false");
    await userEvent.setup().click(more);
    expect(within(list).getAllByRole("listitem")).toHaveLength(6);
    expect(within(list).getByText("f.go").tagName).toBe("CODE");
    expect(screen.getByRole("button", { name: "Show fewer" })).toHaveAttribute("aria-expanded", "true");
    await expectAccessible(container);
  });

  it("shows four whole and nothing for none", async () => {
    const { unmount } = await renderWithI18n(<PathChips items={paths.slice(0, 4)} label="Files" />);
    expect(screen.getAllByRole("listitem")).toHaveLength(4);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    unmount();
    const { container } = await renderWithI18n(<PathChips items={[]} label="Files" />);
    expect(container).toBeEmptyDOMElement();
  });

  it("is translated to Russian", async () => {
    await renderWithI18n(<PathChips items={paths} label="Файлы" />, "ru");
    expect(screen.getByRole("button", { name: "Показать все: 6" })).toBeInTheDocument();
  });
});

describe("Chip", () => {
  it("keeps its words beside an icon", async () => {
    const { container } = await renderWithI18n(<Chip icon={warningIcon}>git — no machine has it</Chip>);
    const chip = container.querySelector(".chip");
    expect(chip).toHaveTextContent("git — no machine has it");
    expect(chip?.querySelector("svg")).not.toBeNull();
  });
});
