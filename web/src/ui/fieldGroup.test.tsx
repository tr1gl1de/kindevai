// KIN-339: controls that answer one question together.
import { createRef } from "react";
import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Checkbox, Radio } from "./Choice";
import { FieldGroup } from "./FieldGroup";

describe("FieldGroup", () => {
  it("is named by its legend and described by its hint and its error", async () => {
    const { container } = await renderWithI18n(
      <FieldGroup legend="Projects" hint="What it may use." error="Choose one.">
        <Checkbox>Shop</Checkbox>
      </FieldGroup>,
    );
    const group = screen.getByRole("group", { name: "Projects" });
    expect(group).toHaveAccessibleDescription("Choose one. What it may use.");
    expect(group).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByRole("alert")).toHaveTextContent("Choose one.");
    await expectAccessible(container);
  });

  it("has no description and no alert while there is nothing to say", async () => {
    await renderWithI18n(<FieldGroup legend="When"><Radio name="w">Always</Radio></FieldGroup>);
    const group = screen.getByRole("group", { name: "When" });
    expect(group).not.toHaveAttribute("aria-describedby");
    expect(group).not.toHaveAttribute("aria-invalid");
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("can be named for screen readers alone, and takes the focus after a failed save", async () => {
    const ref = createRef<HTMLFieldSetElement>();
    await renderWithI18n(<FieldGroup legend="Steps" hideLegend ref={ref}><Checkbox>Merge</Checkbox></FieldGroup>);
    expect(screen.getByText("Steps")).toHaveClass("visually-hidden");
    ref.current?.focus();
    expect(screen.getByRole("group", { name: "Steps" })).toHaveFocus();
  });
});
