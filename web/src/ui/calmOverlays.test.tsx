// KIN-676: tabs are words, and a dialog's footer has one filled button.
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { renderWithI18n } from "../test/render";
import { ConfirmDialog } from "./ConfirmDialog";
import { FormDialog } from "./FormDialog";
import { Tabs } from "./Tabs";

const filled = () => within(screen.getByRole(screen.queryByRole("alertdialog") ? "alertdialog" : "dialog")).getAllByRole("button").filter((b) => !b.classList.contains("ghost"));

describe("calm tabs and dialogs (KIN-676)", () => {
  it("draws a tab as its word, without an icon", async () => {
    await renderWithI18n(<Tabs label="Sections" tabs={[{ id: "a", label: "Plan", content: "one" }, { id: "b", label: "Steps", content: "two" }]} />);
    for (const tab of screen.getAllByRole("tab")) expect(tab.querySelector("svg")).toBeNull();
  });

  it("asks a question with one filled button: the way out is a ghost", async () => {
    await renderWithI18n(<ConfirmDialog title="Delete?" text="It is gone." confirmLabel="Delete" cancelLabel="Keep" onConfirm={() => {}} onCancel={() => {}} />);
    expect(filled().map((b) => b.textContent)).toEqual(["Delete"]);
    expect(screen.getByRole("button", { name: "Keep" })).toHaveFocus();
  });

  it("saves a form with one filled button", async () => {
    await renderWithI18n(
      <FormDialog title="Name" saveLabel="Save name" dirty={false} saving={false} onClose={() => {}} onSubmit={() => {}}>
        <p>Field</p>
      </FormDialog>,
    );
    expect(filled().map((b) => b.textContent)).toEqual(["Save name"]);
  });
});
