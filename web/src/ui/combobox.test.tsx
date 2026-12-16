// KIN-434: a field that picks one of many by typing (shadcn/ui Combobox: Radix popover + cmdk).
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Button } from "./Button";
import { ComboboxField } from "./Combobox";

const REPOS = [
  { value: "shop", label: "acme/shop" },
  { value: "site", label: "acme/site", hint: "Main" },
  { value: "old", label: "acme/old", disabled: true },
];

function Pick({ error, onChange }: { error?: string; onChange?: (v: string) => void }) {
  const [v, setV] = useState<string>();
  return (
    <>
      <ComboboxField label="Repository" hint="Where the agent works." error={error} options={REPOS} value={v} placeholder="Choose a repository"
        searchLabel="Find a repository" emptyText="No repository matches." onValueChange={(x) => { setV(x); onChange?.(x); }} />
      <Button>After</Button>
    </>
  );
}

describe("ComboboxField", () => {
  // jsdom lays nothing out; cmdk scrolls the active option into view.
  Element.prototype.scrollIntoView ??= () => {};

  it("is a labelled combobox with its hint, closed until pressed", async () => {
    const { container } = await renderWithI18n(<Pick />);
    const box = screen.getByRole("combobox", { name: "Repository" });
    expect(box).toHaveTextContent("Choose a repository");
    expect(box).toHaveAccessibleDescription("Where the agent works.");
    expect(box).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("finds an option by typing, takes it by Enter and gives the focus back", async () => {
    const onChange = vi.fn<(v: string) => void>();
    await renderWithI18n(<Pick onChange={onChange} />);
    const user = userEvent.setup();
    const box = screen.getByRole("combobox", { name: "Repository" });
    await user.click(box);
    const search = await screen.findByRole("combobox", { name: "Find a repository" });
    await waitFor(() => expect(search).toHaveFocus());
    expect(box).toHaveAttribute("aria-expanded", "true");
    await user.type(search, "site");
    expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["acme/siteMain"]);
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledExactlyOnceWith("site");
    await waitFor(() => expect(screen.queryByRole("listbox")).not.toBeInTheDocument());
    expect(box).toHaveTextContent("acme/site");
    expect(box).toHaveFocus();
    // Open again: the chosen one is where the arrows start, and the arrows still move.
    await user.click(box);
    expect(await screen.findByRole("option", { name: /acme\/site/ })).toHaveAttribute("aria-selected", "true");
    await user.keyboard("{ArrowUp}");
    expect(screen.getByRole("option", { name: "acme/shop" })).toHaveAttribute("aria-selected", "true");
  });

  it("says when nothing matches, never offers a disabled option, and Escape keeps the value", async () => {
    const onChange = vi.fn<(v: string) => void>();
    await renderWithI18n(<Pick onChange={onChange} />);
    const user = userEvent.setup();
    await user.click(screen.getByRole("combobox", { name: "Repository" }));
    const search = await screen.findByRole("combobox", { name: "Find a repository" });
    await user.type(search, "zzz");
    expect(screen.getByText("No repository matches.")).toBeInTheDocument();
    await user.clear(search);
    expect(screen.getByRole("option", { name: "acme/old" })).toHaveAttribute("aria-disabled", "true");
    await user.click(screen.getByRole("option", { name: "acme/old" }));
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("listbox")).not.toBeInTheDocument());
    expect(screen.getByRole("combobox", { name: "Repository" })).toHaveTextContent("Choose a repository");
    expect(screen.getByRole("combobox", { name: "Repository" })).toHaveFocus();
  });

  it("finds by what the person reads, never by the value behind it", async () => {
    await renderWithI18n(
      <ComboboxField label="Repository" options={[{ value: "repo-7f3a", label: "acme/shop" }]} value={undefined} onValueChange={() => {}}
        placeholder="Choose a repository" searchLabel="Find a repository" emptyText="No repository matches." />,
    );
    const user = userEvent.setup();
    await user.click(screen.getByRole("combobox", { name: "Repository" }));
    const search = await screen.findByRole("combobox", { name: "Find a repository" });
    await user.type(search, "7f3a");
    expect(screen.queryByRole("option")).not.toBeInTheDocument();
    expect(screen.getByText("No repository matches.")).toBeInTheDocument();
    await user.clear(search);
    await user.type(search, "shop");
    expect(screen.getByRole("option", { name: "acme/shop" })).toBeInTheDocument();
  });

  it("marks an error on the field and reads it before the hint, which stays", async () => {
    await renderWithI18n(<Pick error="Choose a repository." />);
    const box = screen.getByRole("combobox", { name: "Repository" });
    expect(box).toBeInvalid();
    expect(box).toHaveAccessibleDescription("Choose a repository. Where the agent works.");
  });
});
