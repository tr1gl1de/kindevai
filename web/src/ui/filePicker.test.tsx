// KIN-337: one way to choose files, for the files of a card and of the plan chat.
import { fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { FilePicker, FileRow } from "./FilePicker";

const plan = new File(["x"], "plan.pdf", { type: "application/pdf" });
const drop = (files: File[]) => fireEvent.drop(screen.getByText("Up to 5 files"), { dataTransfer: { files } });

describe("FilePicker", () => {
  it("takes files from the dialog, the same one again too, and dropped ones", async () => {
    const onFiles = vi.fn<(files: File[]) => void>();
    const { container } = await renderWithI18n(<FilePicker label="Add files" hint="Up to 5 files" onFiles={onFiles} />);
    const input = screen.getByLabelText("Add files");
    expect(input).toHaveAccessibleDescription("Up to 5 files");
    const user = userEvent.setup();
    await user.upload(input, plan);
    await user.upload(input, plan);
    drop([plan]);
    expect(onFiles.mock.calls).toEqual([[[plan]], [[plan]], [[plan]]]);
    await expectAccessible(container);
  });

  it("takes nothing while it is disabled, and a dropped file does not open in its place", async () => {
    const onFiles = vi.fn<(files: File[]) => void>();
    await renderWithI18n(<FilePicker label="Add files" hint="Up to 5 files" disabled onFiles={onFiles} />);
    expect(drop([plan])).toBe(false); // the browser's own answer is off
    expect(screen.getByLabelText("Add files")).toBeDisabled();
    expect(onFiles).not.toHaveBeenCalled();
  });

  it("says in a row how far the file is, or why it was refused", async () => {
    const { container } = await renderWithI18n(
      <ul>
        <FileRow name="plan.pdf" meta="2 MB" progress={{ value: 0.4, label: "Uploading plan.pdf", active: true }} />
        <FileRow name="video.mp4" meta="2 GB" error="The file is larger than 20 MiB." />
      </ul>,
    );
    expect(screen.getByRole("progressbar", { name: "Uploading plan.pdf" })).toHaveAttribute("value", "0.4");
    expect(screen.getByRole("alert")).toHaveTextContent("The file is larger than 20 MiB.");
    await expectAccessible(container);
  });
});
