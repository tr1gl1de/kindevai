// KIN-339: the steps of a wizard, one component for the deploy wizard and Add server.
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { StepPanel, Steps } from "./Wizard";

const steps = [
  { id: "a", label: "Address" },
  { id: "b", label: "Key" },
  { id: "c", label: "Check" },
];

describe("Steps", () => {
  it("names the current step and says which ones are done", async () => {
    const { container } = await renderWithI18n(<Steps label="Steps" steps={steps} current="b" doneText="(done)" />);
    const items = within(screen.getByRole("list", { name: "Steps" })).getAllByRole("listitem");
    expect(items.map((i) => i.getAttribute("aria-current"))).toEqual([null, "step", null]);
    expect(items.map((i) => i.textContent)).toEqual(["1Address(done)", "2Key", "3Check"]);
    await expectAccessible(container);
  });
});

describe("StepPanel", () => {
  it("is a region named by its heading, which takes the focus when the step opens", async () => {
    await renderWithI18n(<StepPanel title="Key" footer={<p>Next</p>}>Text</StepPanel>);
    expect(screen.getByRole("region", { name: "Key" })).toHaveTextContent("TextNext");
    expect(screen.getByRole("heading", { name: "Key" })).toHaveFocus();
  });

  it("leaves the focus alone on page load", async () => {
    await renderWithI18n(<StepPanel title="Key" focus={false}>Text</StepPanel>);
    expect(screen.getByRole("heading", { name: "Key" })).not.toHaveFocus();
  });
});
