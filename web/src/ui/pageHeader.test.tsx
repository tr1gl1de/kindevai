import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Badge } from "./Badge";
import { Button } from "./Button";
import { PageHeader } from "./PageHeader";

describe("PageHeader (KIN-270)", () => {
  it("has the way back, the focused title with its state, the main action and the rest in a menu", async () => {
    const onDisable = vi.fn<() => void>();
    const { container } = await renderWithI18n(
      <MemoryRouter>
        <PageHeader
          back={{ to: "/runners", label: "All runners" }}
          title="build-01"
          status={<Badge tone="success">Online</Badge>}
          action={<Button variant="primary">Approve</Button>}
          menu={{ label: "More actions for build-01", items: [{ id: "disable", label: "Disable", danger: true, onSelect: onDisable }] }}
        />
      </MemoryRouter>,
    );
    expect(screen.getByRole("link", { name: "All runners" })).toHaveAttribute("href", "/runners");
    const title = screen.getByRole("heading", { level: 1 });
    expect(title).toHaveAccessibleName("build-01"); // the state is beside the heading, not in it
    expect(title).toHaveFocus();
    expect(screen.getByText("Online")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Approve" })).toHaveClass("primary");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "More actions for build-01" }));
    await expectAccessible(container);
    await user.click(within(screen.getByRole("menu")).getByRole("menuitem", { name: "Disable" }));
    expect(onDisable).toHaveBeenCalled();
  });

  it("is only a title when there is nothing else, and has no menu without items", async () => {
    await renderWithI18n(<PageHeader title="Alerts" menu={{ label: "More", items: [] }} />);
    expect(screen.getByRole("heading", { level: 1, name: "Alerts" })).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });
});
