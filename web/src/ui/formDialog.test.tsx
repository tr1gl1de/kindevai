import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { renderWithI18n } from "../test/render";
import { TextField } from "./Field";
import { FormDialog } from "./FormDialog";

function Page({ onSave = () => undefined }: { onSave?: (v: string) => void }) {
  const [open, setOpen] = useState(false);
  const [value, setValue] = useState("");
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Edit name
      </button>
      {open && (
        <FormDialog title="Name" saveLabel="Save name" dirty={value !== ""} saving={false} onClose={() => setOpen(false)} onSubmit={() => onSave(value)}>
          <TextField label="Name" value={value} onChange={(e) => setValue(e.target.value)} />
        </FormDialog>
      )}
    </>
  );
}

describe("FormDialog (KIN-279)", () => {
  it("is a named form in a dialog whose one save button submits it, also with Enter", async () => {
    const onSave = vi.fn<(v: string) => void>();
    await renderWithI18n(<Page onSave={onSave} />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Edit name" }));
    const dialog = screen.getByRole("dialog", { name: "Name" });
    expect(within(dialog).getByRole("form", { name: "Name" })).toBeInTheDocument();
    await user.type(within(dialog).getByRole("textbox", { name: "Name" }), "a{Enter}");
    expect(onSave).toHaveBeenLastCalledWith("a");
    await user.click(within(dialog).getByRole("button", { name: "Save name" }));
    expect(onSave).toHaveBeenCalledTimes(2);
  });

  it("closes at once while nothing was typed and gives the focus back", async () => {
    await renderWithI18n(<Page />);
    const user = userEvent.setup();
    const opener = screen.getByRole("button", { name: "Edit name" });
    await user.click(opener);
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  it.each(["cancel", "close"])("asks before what was typed is lost (the browser's %s)", async (event) => {
    await renderWithI18n(<Page />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Edit name" }));
    const dialog = screen.getByRole<HTMLDialogElement>("dialog", { name: "Name" });
    await user.type(within(dialog).getByRole("textbox", { name: "Name" }), "a");
    if (event === "cancel") dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
    else dialog.close(); // Chrome closes it without asking on a second Escape
    const question = await screen.findByRole("alertdialog");
    await user.click(within(question).getByRole("button", { name: "Keep editing" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(dialog.open).toBe(true);
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
    expect(within(dialog).getByRole("textbox", { name: "Name" })).toHaveValue("a");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Discard changes" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Edit name" })).toHaveFocus();
  });
});
