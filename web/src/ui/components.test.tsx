// KIN-156: the shared design-system components (Brand System v1.0). Each variant renders the shared classes the
// stylesheet styles, works with the keyboard and passes axe.
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { primaryOverflow } from "../test/hierarchy";
import { stubContainerWidth, stubViewport } from "../test/viewport";
import { Button, IconButton } from "./Button";
import { Card, Section } from "./Card";
import { DataTable, type Column } from "./DataTable";
import { DescriptionList } from "./DescriptionList";
import { SelectField, TextAreaField, TextField } from "./Field";
import { Dialog } from "./Dialog";
import { Menu } from "./Menu";
import { Tabs } from "./Tabs";
import { Toolbar } from "./Toolbar";

const Plus = () => (
  <svg viewBox="0 0 16 16" width="16" height="16">
    <path d="M8 2v12M2 8h12" stroke="currentColor" />
  </svg>
);

describe("Button", () => {
  it.each([
    ["primary", ["button", "primary"]],
    ["secondary", ["button"]],
    ["ghost", ["button", "ghost"]],
    ["danger", ["button", "danger"]],
  ] as const)("renders the %s variant", async (variant, classes) => {
    const { container } = await renderWithI18n(<Button variant={variant}>Save</Button>);
    const button = screen.getByRole("button", { name: "Save" });
    expect(button).toHaveClass(...classes);
    expect(button).toHaveAttribute("type", "button");
    await expectAccessible(container);
  });

  it("defaults to secondary, so a primary is always a deliberate choice", async () => {
    await renderWithI18n(<Button>Cancel</Button>);
    expect(screen.getByRole("button", { name: "Cancel" }).className).toBe("button");
  });

  it("has a small size", async () => {
    await renderWithI18n(<Button size="sm">Edit</Button>);
    expect(screen.getByRole("button", { name: "Edit" })).toHaveClass("button-sm");
  });

  it("shows progress text and stays disabled while loading", async () => {
    const onClick = vi.fn<() => void>();
    const { container } = await renderWithI18n(
      <Button variant="primary" loading loadingText="Saving…" onClick={onClick}>
        Save
      </Button>,
    );
    const button = screen.getByRole("button", { name: "Saving…" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button.querySelector(".spinner")).toHaveAttribute("aria-hidden", "true");
    await userEvent.setup().click(button);
    expect(onClick).not.toHaveBeenCalled();
    await expectAccessible(container);
  });

  it("puts a decorative icon before the label", async () => {
    await renderWithI18n(<Button icon={<Plus />}>Add runner</Button>);
    const button = screen.getByRole("button", { name: "Add runner" });
    expect(button.querySelector(".button-icon")).toHaveAttribute("aria-hidden", "true");
  });

  it("submits a form when asked to", async () => {
    await renderWithI18n(<Button type="submit">Create</Button>);
    expect(screen.getByRole("button", { name: "Create" })).toHaveAttribute("type", "submit");
  });
});

describe("IconButton", () => {
  it("names an icon-only button and keeps the icon decorative", async () => {
    const onClick = vi.fn<() => void>();
    const { container } = await renderWithI18n(<IconButton label="Close panel" icon={<Plus />} onClick={onClick} />);
    const button = screen.getByRole("button", { name: "Close panel" });
    expect(button).toHaveClass("button", "ghost", "icon-button");
    expect(button.querySelector("svg")?.closest("[aria-hidden]")).not.toBeNull();
    await userEvent.setup().click(button);
    expect(onClick).toHaveBeenCalledOnce();
    await expectAccessible(container);
  });
});

describe("Card and Section", () => {
  it("names a card region by its header and keeps footer actions apart", async () => {
    const { container } = await renderWithI18n(
      <Card title="Runners" actions={<Button size="sm">Refresh</Button>} footer={<Button variant="primary">Open runners</Button>}>
        <p>2 online</p>
      </Card>,
    );
    const card = screen.getByRole("region", { name: "Runners" });
    expect(card).toHaveClass("card");
    expect(within(card).getByRole("heading", { level: 2, name: "Runners" })).toBeInTheDocument();
    expect(card.querySelector(".card-header .card-actions")).toHaveTextContent("Refresh");
    expect(card.querySelector(".card-body")).toHaveTextContent("2 online");
    expect(card.querySelector(".card-footer")).toHaveTextContent("Open runners");
    await expectAccessible(container);
  });

  it("marks a card that needs attention with the warning surface", async () => {
    await renderWithI18n(
      <Card title="Integrations" tone="warn" headingLevel={3}>
        <p>Not configured</p>
      </Card>,
    );
    expect(screen.getByRole("region", { name: "Integrations" })).toHaveClass("card", "warn");
    expect(screen.getByRole("heading", { level: 3, name: "Integrations" })).toBeInTheDocument();
  });

  it("renders a section with a heading, description and actions", async () => {
    const { container } = await renderWithI18n(
      <Section title="Pending tokens" description="Tokens that can still enroll a machine." actions={<Button size="sm">Refresh</Button>}>
        <p>None</p>
      </Section>,
    );
    const section = screen.getByRole("region", { name: "Pending tokens" });
    expect(section).toHaveClass("page-section");
    expect(within(section).getByText("Tokens that can still enroll a machine.")).toHaveClass("muted");
    expect(section.querySelector(".section-head")).toHaveTextContent("Refresh");
    await expectAccessible(container);
  });
});

describe("DescriptionList", () => {
  it("pairs labels with values and sets keys and fingerprints in mono", async () => {
    const { container } = await renderWithI18n(
      <DescriptionList
        items={[
          { label: "Platform", value: "linux/amd64" },
          { label: "Fingerprint", value: "SHA256:abc", mono: true },
        ]}
      />,
    );
    const list = container.querySelector("dl")!;
    expect(list).toHaveClass("details");
    const terms = within(list).getAllByRole("term");
    const values = within(list).getAllByRole("definition");
    expect(terms.map((d) => d.textContent)).toEqual(["Platform", "Fingerprint"]);
    expect(values[0]).not.toHaveClass("mono-value");
    expect(values[1]).toHaveClass("mono-value");
    await expectAccessible(container);
  });
});

type Row = { id: string; name: string; size: number };
const rows: Row[] = [
  { id: "a", name: "beta", size: 2 },
  { id: "b", name: "alpha", size: 10 },
  { id: "c", name: "gamma", size: 1 },
];
const columns: Column<Row>[] = [
  { key: "name", header: "Name", render: (r) => r.name, sortValue: (r) => r.name },
  { key: "size", header: "Size", render: (r) => `${r.size} GB`, sortValue: (r) => r.size },
];
const renderTable = (props: Partial<Parameters<typeof DataTable<Row>>[0]> = {}, lang?: Parameters<typeof renderWithI18n>[1]) =>
  renderWithI18n(
    <MemoryRouter>
      <DataTable caption="Volumes" columns={columns} rows={rows} rowKey={(r) => r.id} {...props} />
    </MemoryRouter>,
    lang,
  );
const names = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("cell")[0]!.textContent);

describe("DataTable", () => {
  it("renders a captioned table", async () => {
    const { container } = await renderTable();
    const table = screen.getByRole("table", { name: "Volumes" });
    expect(table).toHaveClass("data-table");
    expect(table.closest(".table-wrap")).not.toBeNull();
    expect(names()).toEqual(["beta", "alpha", "gamma"]);
    await expectAccessible(container);
  });

  it("draws the sort state as an icon and says it in words", async () => {
    const user = userEvent.setup();
    await renderTable();
    const header = screen.getByRole("columnheader", { name: /Size/ });
    const button = within(header).getByRole("button");
    const icon = () => button.querySelector("svg.sort-icon")!.innerHTML;
    expect(button).toHaveTextContent(/^Sizesortable$/);
    const unsorted = icon();
    await user.click(button);
    // aria-sort on the header says the direction; words of its own would say it twice.
    expect(button).toHaveTextContent(/^Size$/);
    const ascending = icon();
    await user.click(button);
    expect(button).toHaveTextContent(/^Size$/);
    expect(new Set([unsorted, ascending, icon()]).size).toBe(3);
  });

  it("sorts by a column header, ascending then descending, and says so with aria-sort", async () => {
    const user = userEvent.setup();
    const { container } = await renderTable();
    const header = screen.getByRole("columnheader", { name: /Size/ });
    expect(header).not.toHaveAttribute("aria-sort");
    await user.click(within(header).getByRole("button", { name: /Size/ }));
    expect(header).toHaveAttribute("aria-sort", "ascending");
    expect(names()).toEqual(["gamma", "beta", "alpha"]);
    await user.click(within(header).getByRole("button", { name: /Size/ }));
    expect(header).toHaveAttribute("aria-sort", "descending");
    expect(names()).toEqual(["alpha", "beta", "gamma"]);
    const name = screen.getByRole("columnheader", { name: /Name/ });
    await user.click(within(name).getByRole("button"));
    expect(names()).toEqual(["alpha", "beta", "gamma"]);
    expect(header).not.toHaveAttribute("aria-sort");
    await expectAccessible(container);
  });

  it("keeps tied rows in their original order in both directions", async () => {
    const tied: Row[] = [
      { id: "a", name: "first", size: 1 },
      { id: "b", name: "second", size: 1 },
      { id: "c", name: "big", size: 5 },
    ];
    await renderTable({ rows: tied, initialSort: { key: "size", dir: "desc" } });
    expect(names()).toEqual(["big", "first", "second"]);
  });

  it("starts from a given sort", async () => {
    await renderTable({ initialSort: { key: "size", dir: "desc" } });
    expect(names()).toEqual(["alpha", "beta", "gamma"]);
  });

  it("links the first column of each row and makes the whole row the link's target", async () => {
    const { container } = await renderTable({ rowHref: (r) => `/volumes/${r.id}` });
    const link = screen.getByRole("link", { name: "alpha" });
    expect(link).toHaveAttribute("href", "/volumes/b");
    expect(link).toHaveClass("row-link");
    expect(link.closest("tr")).toHaveClass("linked-row");
    await expectAccessible(container);
  });

  it("shows the loading slot while rows are unknown", async () => {
    await renderTable({ rows: undefined });
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByText("Loading…").closest("[aria-busy]")).toBeInTheDocument();
  });

  it("shows the error slot instead of rows", async () => {
    await renderTable({ error: <p role="alert">Cannot load volumes.</p> });
    expect(screen.getByRole("alert")).toHaveTextContent("Cannot load volumes.");
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  it("shows the empty slot for no rows", async () => {
    await renderTable({ rows: [], empty: <p>No volumes yet.</p> });
    expect(screen.getByText("No volumes yet.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });

  describe("on a phone", () => {
    let restore: () => void = () => {};
    beforeEach(() => {
      restore = stubViewport(390);
    });
    afterEach(() => restore());

    const listed = () => within(screen.getByRole("list", { name: "Volumes" })).getAllByRole("listitem").map((r) => r.querySelector(".data-list-title")!.textContent);

    it("sorts with a Sort by select, since a list has no header row", async () => {
      const user = userEvent.setup();
      const { container } = await renderTable();
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      const select = screen.getByRole("combobox", { name: "Sort by" });
      expect(within(select).getAllByRole("option").map((o) => o.textContent)).toEqual([
        "Default order",
        "Name, ascending",
        "Name, descending",
        "Size, ascending",
        "Size, descending",
      ]);
      await user.selectOptions(select, "Size, descending");
      expect(listed()).toEqual(["alpha", "beta", "gamma"]);
      await user.selectOptions(select, "Default order");
      expect(listed()).toEqual(["beta", "alpha", "gamma"]);
      await expectAccessible(container);
    });

    // KIN-270: a list row is the title, the state and one line of facts; the rest is on the record's page.
    const full: Column<Row>[] = [
      { key: "select", header: "Select", hideHeader: true, inList: "lead", render: (r) => <input type="checkbox" aria-label={`Select ${r.name}`} /> },
      { key: "name", header: "Name", linkText: (r) => r.name, render: (r) => <div className="muted">VOL-{r.id}</div> },
      { key: "state", header: "State", inList: "status", render: () => <span className="badge">Healthy</span> },
      { key: "size", header: "Size", inList: "facts", render: (r) => `${r.size} GB` },
      { key: "owner", header: "Owner", inList: "facts", render: () => null },
      { key: "note", header: "Note", render: (r) => `note ${r.id}` },
      { key: "go", header: "Actions", hideHeader: true, render: (r) => <button type="button">Remove {r.name}</button> },
    ];

    it("draws a row as title, state and facts, and leaves the other fields to the record's page", async () => {
      const { container } = await renderTable({ columns: full.slice(1), rowHref: (r) => `/volumes/${r.id}` });
      const row = within(screen.getByRole("list", { name: "Volumes" })).getAllByRole("listitem")[0]!;
      expect(within(row).getByRole("link", { name: "beta" })).toHaveAttribute("href", "/volumes/a");
      expect(row.querySelector(".data-list-status")).toHaveTextContent("State: Healthy");
      expect([...row.querySelectorAll(".data-list-fact")].map((x) => x.textContent)).toEqual(["VOL-a", "Size: 2 GB"]); // nothing for an empty fact
      expect(within(row).getByRole("button", { name: "Remove beta" })).toBeInTheDocument();
      expect(screen.queryByText("note a")).not.toBeInTheDocument();
      expect(within(row).queryByRole("button", { name: /Details/ })).not.toBeInTheDocument();
      await expectAccessible(container);
    });

    it("opens the other fields under the row when the record has no page", async () => {
      const user = userEvent.setup();
      const { container } = await renderTable({ columns: full });
      const row = within(screen.getByRole("list", { name: "Volumes" })).getAllByRole("listitem")[1]!;
      expect(within(row).getByRole("checkbox", { name: "Select alpha" })).toBeInTheDocument();
      const toggle = within(row).getByRole("button", { name: "Details alpha" });
      expect(toggle).toHaveAttribute("aria-expanded", "false");
      await user.click(toggle);
      expect(toggle).toHaveAttribute("aria-expanded", "true");
      const facts = document.getElementById(toggle.getAttribute("aria-controls")!)!;
      // Every field but the title and the state, also a fact the line above had no room for.
      expect(within(facts).getAllByRole("term").map((x) => x.textContent)).toEqual(["Size", "Owner", "Note"]);
      expect(within(facts).getByText("note b")).toBeInTheDocument();
      await expectAccessible(container);
      await user.click(toggle);
      expect(screen.queryByText("note b")).not.toBeInTheDocument();
    });

    it("shows the current sort in the select and names it in Russian", async () => {
      await renderTable({ initialSort: { key: "name", dir: "asc" } }, "ru");
      expect(screen.getByRole("combobox", { name: "Сортировка" })).toHaveDisplayValue("Name, по возрастанию");
    });

    it("offers no Sort by select without sortable columns", async () => {
      await renderTable({ columns: columns.map((c) => ({ key: c.key, header: c.header, render: c.render })) });
      expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    });

    it("offers no Sort by select for a single row", async () => {
      await renderTable({ rows: rows.slice(0, 1) });
      expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    });
  });

  it("keeps the sort buttons in the header and shows no Sort by select on wider screens", async () => {
    const restore = stubViewport(1024);
    try {
      await renderTable();
      expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
      expect(within(screen.getByRole("columnheader", { name: /Size/ })).getByRole("button")).toBeInTheDocument();
    } finally {
      restore();
    }
  });
});

// KIN-179: a table next to the context panel is narrow on a wide screen: the list layout follows the table's own
// width (each table says below which width its columns no longer fit), not the viewport's.
describe("DataTable in a narrow container", () => {
  let restoreViewport: () => void = () => {};
  let container: ReturnType<typeof stubContainerWidth>;
  beforeEach(() => {
    restoreViewport = stubViewport(1440);
    container = stubContainerWidth(760);
  });
  afterEach(() => {
    container.restore();
    restoreViewport();
  });

  it("shows a list with a Sort by select below the table's width, and the table again when it fits", async () => {
    const { container: dom } = await renderTable({ listBelow: 960 });
    expect(screen.getByRole("list", { name: "Volumes" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Sort by" })).toBeInTheDocument();
    await expectAccessible(dom);
    act(() => container.resize(1100));
    expect(screen.queryByRole("list")).not.toBeInTheDocument();
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(within(screen.getByRole("columnheader", { name: /Size/ })).getByRole("button")).toBeInTheDocument();
  });

  // KIN-182: beside the context panel (1440 px) and on a tablet, a list drops its low-priority columns, not its table.
  it("drops the columns that do not fit before it becomes a list", async () => {
    const withPriority: Column<Row>[] = [
      ...columns,
      { key: "note", header: "Note", render: (r) => `note ${r.id}`, hideBelow: 900 },
    ];
    await renderTable({ columns: withPriority, listBelow: 600 });
    expect(screen.getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      expect.stringContaining("Name"),
      expect.stringContaining("Size"),
    ]);
    expect(screen.queryByText("note a")).not.toBeInTheDocument();
    act(() => container.resize(1000));
    expect(screen.getByRole("columnheader", { name: "Note" })).toBeInTheDocument();
    expect(screen.getByText("note a")).toBeInTheDocument();
    act(() => container.resize(500));
    expect(screen.getByRole("list", { name: "Volumes" })).toBeInTheDocument();
  });

  // KIN-276: what dropped out is one press away, as in a list row.
  it("opens the columns that dropped out in the row's details", async () => {
    const user = userEvent.setup();
    await renderTable({
      columns: [...columns, { key: "note", header: "Note", render: (r) => `note ${r.id}`, hideBelow: 900 }],
      listBelow: 600,
      details: { label: "Details", name: (r) => r.name, render: (r) => `more about ${r.name}`, withDropped: true },
    });
    await user.click(screen.getByRole("button", { name: /Details: alpha/ }));
    expect(screen.getByRole("term")).toHaveTextContent("Note");
    expect(screen.getByText("note b")).toBeInTheDocument();
    expect(screen.getByText("more about alpha")).toBeInTheDocument();
    act(() => container.resize(1000)); // the column is back: not said twice
    expect(screen.getAllByText("note b")).toHaveLength(1);
    expect(screen.queryByRole("term")).not.toBeInTheDocument();
  });

  // The Storage page's details tell the forecast themselves: what dropped out is not added unasked.
  it("leaves the details alone unless the table asks for the dropped columns", async () => {
    const user = userEvent.setup();
    await renderTable({
      columns: [...columns, { key: "note", header: "Note", render: (r) => `note ${r.id}`, hideBelow: 900 }],
      listBelow: 600,
      details: { label: "Details", name: (r) => r.name, render: (r) => `more about ${r.name}` },
    });
    await user.click(screen.getByRole("button", { name: /Details: alpha/ }));
    expect(screen.getByText("more about alpha")).toBeInTheDocument();
    expect(screen.queryByText("note b")).not.toBeInTheDocument();
  });

  it("never drops the first column and does not order by a column it no longer shows", async () => {
    const lowPriority: Column<Row>[] = [
      { ...columns[0]!, hideBelow: 2000 },
      { ...columns[1]!, hideBelow: 900 },
    ];
    await renderTable({ columns: lowPriority, listBelow: 600, initialSort: { key: "size", dir: "desc" } });
    expect(screen.getByRole("columnheader", { name: /Name/ })).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: /Size/ })).not.toBeInTheDocument();
    expect(names()).toEqual(["beta", "alpha", "gamma"]); // the server order
    act(() => container.resize(1000));
    expect(screen.getByRole("columnheader", { name: /Size/ })).toHaveAttribute("aria-sort", "descending");
    expect(names()).toEqual(["alpha", "beta", "gamma"]);
  });

  it("keeps a narrow table a table down to the phone layout's width", async () => {
    await renderTable();
    expect(screen.getByRole("table")).toBeInTheDocument();
    act(() => container.resize(700));
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
  });
});

describe("fields", () => {
  it("cap their width at a readable measure, wider for text areas, full on request", async () => {
    await renderWithI18n(
      <>
        <TextField label="Login" />
        <SelectField label="Project">
          <option>Alpha</option>
        </SelectField>
        <TextAreaField label="Rules" />
        <TextField label="Limit" measure="short" />
        <TextField label="Webhook URL" measure="full" />
      </>,
    );
    const field = (name: string) => screen.getByLabelText(name).closest(".field");
    expect(field("Login")).toHaveClass("field-medium");
    expect(field("Project")).toHaveClass("field-medium");
    expect(field("Rules")).toHaveClass("field-long");
    expect(field("Limit")).toHaveClass("field-short");
    expect(field("Webhook URL")).toHaveClass("field-full");
  });
});

describe("Tabs", () => {
  const tabs = [
    { id: "general", label: "General", content: <p>General settings</p> },
    { id: "runners", label: "Runners", content: <p>Runner settings</p> },
    { id: "danger", label: "Danger zone", content: <p>Delete project</p> },
  ];

  it("shows one panel at a time and moves with the arrow, Home and End keys", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(<Tabs label="Project settings" tabs={tabs} />);
    const list = screen.getByRole("tablist", { name: "Project settings" });
    const [general, runners, danger] = within(list).getAllByRole("tab");
    expect(general).toHaveAttribute("aria-selected", "true");
    expect(runners).toHaveAttribute("tabindex", "-1");
    expect(runners).not.toHaveAttribute("aria-controls"); // its panel is not rendered
    expect(general).toHaveAttribute("aria-controls", screen.getByRole("tabpanel").id);
    expect(screen.getByRole("tabpanel", { name: "General" })).toHaveTextContent("General settings");
    await expectAccessible(container);

    await user.click(general!);
    await user.keyboard("{ArrowRight}");
    expect(runners).toHaveFocus();
    expect(runners).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: "Runners" })).toHaveTextContent("Runner settings");
    expect(screen.queryByText("General settings")).not.toBeInTheDocument();
    await user.keyboard("{End}");
    expect(danger).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    expect(general).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(danger).toHaveFocus();
    await user.keyboard("{Home}");
    expect(general).toHaveAttribute("aria-selected", "true");
    await expectAccessible(container);
  });

  it("can be controlled, e.g. by the URL", async () => {
    const onSelect = vi.fn<(id: string, via: "pointer" | "keyboard") => void>();
    await renderWithI18n(<Tabs label="Project settings" tabs={tabs} selected="runners" onSelect={onSelect} />);
    expect(screen.getByRole("tab", { name: "Runners" })).toHaveAttribute("aria-selected", "true");
    await userEvent.setup().click(screen.getByRole("tab", { name: "Danger zone" }));
    expect(onSelect).toHaveBeenCalledWith("danger", "pointer");
    await userEvent.setup().keyboard("{ArrowLeft}");
    expect(onSelect).toHaveBeenLastCalledWith("general", "keyboard");
  });

  it("selects on a click without a press, as screen readers and voice control send it (KIN-432 review)", async () => {
    const onSelect = vi.fn<(id: string, via: "pointer" | "keyboard") => void>();
    await renderWithI18n(<Tabs label="Project settings" tabs={tabs} onSelect={onSelect} />);
    fireEvent.click(screen.getByRole("tab", { name: "Danger zone" }));
    expect(onSelect).toHaveBeenCalledExactlyOnceWith("danger", "pointer");
    expect(screen.getByRole("tab", { name: "Danger zone" })).toHaveAttribute("aria-selected", "true");
  });

  it.each(["{Enter}", " "])("asks once for %s, also on the tab already selected (KIN-160: the page moves the focus into it)", async (key) => {
    const onSelect = vi.fn<(id: string, via: "pointer" | "keyboard") => void>();
    await renderWithI18n(<Tabs label="Project settings" tabs={tabs} selected="runners" onSelect={onSelect} />);
    screen.getByRole("tab", { name: "Danger zone" }).focus();
    await userEvent.setup().keyboard(key);
    expect(onSelect).toHaveBeenCalledExactlyOnceWith("danger", "pointer");
    screen.getByRole("tab", { name: "Runners" }).focus();
    await userEvent.setup().keyboard(key);
    expect(onSelect).toHaveBeenLastCalledWith("runners", "pointer");
    expect(onSelect).toHaveBeenCalledTimes(2);
  });

  it("asks the owner once per click, also when the owner holds the change back (KIN-432)", async () => {
    const onSelect = vi.fn<(id: string, via: "pointer" | "keyboard") => void>();
    await renderWithI18n(<Tabs label="Project settings" tabs={tabs} selected="runners" onSelect={onSelect} />);
    await userEvent.setup().click(screen.getByRole("tab", { name: "Danger zone" }));
    expect(onSelect).toHaveBeenCalledOnce(); // e.g. one "unsaved changes" question, not two
    expect(screen.getByRole("tab", { name: "Runners" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: "Runners" })).toBeInTheDocument();
  });
});

// KIN-179: on a phone the tab row is wider than the screen; the hidden side fades out so the row reads as scrollable.
describe("Tabs wider than the screen", () => {
  const many = ["Overview", "Members", "Repositories and YouTrack", "Agents", "Integrations"].map((l) => ({
    id: l.toLowerCase(), label: l, content: <p>{l} panel</p> }));

  it("marks the side with more tabs, and both sides in the middle", async () => {
    await renderWithI18n(<Tabs label="Project" tabs={many} />);
    const list = screen.getByRole("tablist", { name: "Project" });
    const scroll = (left: number, width = 390) => {
      Object.defineProperty(list, "scrollWidth", { configurable: true, value: 700 });
      Object.defineProperty(list, "clientWidth", { configurable: true, value: width });
      Object.defineProperty(list, "scrollLeft", { configurable: true, value: left });
      act(() => void list.dispatchEvent(new Event("scroll")));
    };
    scroll(0);
    expect(list).toHaveAttribute("data-more", "end");
    scroll(150);
    expect(list).toHaveAttribute("data-more", "both");
    scroll(310);
    expect(list).toHaveAttribute("data-more", "start");
    scroll(0, 700);
    expect(list).not.toHaveAttribute("data-more");
  });
});

describe("Toolbar", () => {
  it("groups related controls under a name", async () => {
    const { container } = await renderWithI18n(
      <Toolbar label="Filter alerts">
        <Button size="sm">Active</Button>
        <Button size="sm">All</Button>
      </Toolbar>,
    );
    const bar = screen.getByRole("group", { name: "Filter alerts" });
    expect(bar).toHaveClass("toolbar");
    expect(within(bar).getAllByRole("button")).toHaveLength(2);
    await expectAccessible(container);
  });
});

describe("a field's error (KIN-573)", () => {
  it("carries an icon beside its words, not a symbol drawn by CSS", async () => {
    const { container } = await renderWithI18n(<TextField label="Login" error="Enter the login." />);
    const error = screen.getByText("Enter the login.").closest(".field-error")!;
    expect(error.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByLabelText("Login")).toHaveAccessibleDescription("Enter the login.");
    await expectAccessible(container);
  });
});

describe("Menu", () => {
  const setup = async () => {
    const disable = vi.fn<() => void>();
    const remove = vi.fn<() => void>();
    const user = userEvent.setup();
    const utils = await renderWithI18n(
      <>
        <Menu
          label="Actions for alice"
          items={[
            { id: "disable", label: "Disable", onSelect: disable },
            { id: "reset", label: "Reset password", onSelect: () => {}, disabled: true },
            { id: "remove", label: "Remove", onSelect: remove, danger: true },
          ]}
        />
        <button type="button">Elsewhere</button>
      </>,
    );
    return { ...utils, user, disable, remove };
  };

  it("opens from the overflow button, moves with arrows and closes with Escape back on the button", async () => {
    const { container, user } = await setup();
    const trigger = screen.getByRole("button", { name: "Actions for alice" });
    expect(trigger).toHaveAttribute("aria-haspopup", "menu");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    await expectAccessible(container);

    await user.click(trigger);
    const menu = screen.getByRole("menu", { name: "Actions for alice" });
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    const [disable, reset, remove] = within(menu).getAllByRole("menuitem");
    expect(disable).toHaveFocus();
    expect(reset).toHaveAttribute("aria-disabled", "true");
    expect(remove).toHaveClass("danger");
    await expectAccessible(container);
    await user.keyboard("{ArrowDown}");
    expect(remove).toHaveFocus(); // skips the disabled item
    await user.keyboard("{ArrowDown}");
    expect(disable).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(remove).toHaveFocus();
    await user.keyboard("{Home}");
    expect(disable).toHaveFocus();
    await user.keyboard("{End}");
    expect(remove).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("closes on Tab with focus back on the button, so Tab moves on from there", async () => {
    const { user } = await setup();
    const trigger = screen.getByRole("button", { name: "Actions for alice" });
    await user.click(trigger);
    await user.keyboard("{Tab}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Elsewhere" })).toHaveFocus();
  });

  it("closes with Escape while focus is on the open menu's button", async () => {
    const { user } = await setup();
    const trigger = screen.getByRole("button", { name: "Actions for alice" });
    await user.click(trigger);
    trigger.focus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("runs the chosen item once, closes and returns focus to the button", async () => {
    const { user, remove } = await setup();
    const trigger = screen.getByRole("button", { name: "Actions for alice" });
    await user.click(trigger);
    await user.click(screen.getByRole("menuitem", { name: "Remove" }));
    expect(remove).toHaveBeenCalledOnce();
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("ignores a disabled item and closes on an outside click", async () => {
    const { user } = await setup();
    await user.click(screen.getByRole("button", { name: "Actions for alice" }));
    await user.click(screen.getByRole("menuitem", { name: "Reset password" }));
    expect(screen.getByRole("menu")).toBeInTheDocument();
    await act(async () => {
      await user.click(screen.getByRole("button", { name: "Elsewhere" }));
    });
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  it("opens inside the dialog it is in, so the modal dialog does not cover or disable it (KIN-432)", async () => {
    const user = userEvent.setup();
    const onClose = vi.fn<() => void>();
    await renderWithI18n(
      <Dialog title="Repository" onClose={onClose}>
        <Menu label="Actions for repo" items={[{ id: "remove", label: "Remove", onSelect: () => {} }]} />
      </Dialog>,
    );
    await user.click(screen.getByRole("button", { name: "Actions for repo" }));
    const menu = screen.getByRole("menu", { name: "Actions for repo" });
    expect(menu.closest("dialog")).toBe(screen.getByRole("dialog", { name: "Repository" }));
    expect(screen.getByRole("menuitem", { name: "Remove" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled(); // Escape closed only the menu
    expect(screen.getByRole("button", { name: "Actions for repo" })).toHaveFocus();
  });

  it("leaves the focus where the chosen action put it, e.g. a rename field (KIN-432 review)", async () => {
    const user = userEvent.setup();
    const Rename = () => {
      const [editing, setEditing] = useState(false);
      return (
        <>
          <Menu label="Actions for notes" items={[{ id: "rename", label: "Rename", onSelect: () => setEditing(true) }]} />
          {editing && <input aria-label="New name" ref={(el) => el?.focus()} />}
        </>
      );
    };
    await renderWithI18n(<Rename />);
    await user.click(screen.getByRole("button", { name: "Actions for notes" }));
    await user.click(screen.getByRole("menuitem", { name: "Rename" }));
    await waitFor(() => expect(screen.queryByRole("menu")).not.toBeInTheDocument());
    // Radix gives the focus back in a zero timeout after the menu unmounts: let that tick run.
    await act(() => new Promise<void>((done) => setTimeout(done, 0)));
    expect(screen.getByRole("textbox", { name: "New name" })).toHaveFocus();
  });

  it.each(["scroll", "resize"])("closes when the page %ss, as it would leave the button behind (KIN-156)", async (kind) => {
    const { user } = await setup();
    await user.click(screen.getByRole("button", { name: "Actions for alice" }));
    expect(screen.getByRole("menu")).toBeInTheDocument();
    // Scrolling the menu's own list keeps it open.
    act(() => void screen.getByRole("menu").dispatchEvent(new Event("scroll")));
    expect(screen.getByRole("menu")).toBeInTheDocument();
    act(() => void (kind === "scroll" ? document : window).dispatchEvent(new Event(kind)));
    await waitFor(() => expect(screen.queryByRole("menu")).not.toBeInTheDocument());
  });

  it("adds no <style> element: the CSP (default-src 'self') would refuse it (KIN-432)", async () => {
    const { user } = await setup();
    const before = document.querySelectorAll("style").length;
    await user.click(screen.getByRole("button", { name: "Actions for alice" }));
    expect(screen.getByRole("menu")).toBeInTheDocument();
    expect(document.querySelectorAll("style")).toHaveLength(before);
  });
});

describe("action hierarchy check", () => {
  it("flags a section with two primary buttons and accepts one per section", async () => {
    const { container } = await renderWithI18n(
      <>
        <section aria-label="One">
          <Button variant="primary">Save</Button>
          <Button>Cancel</Button>
        </section>
        <section aria-label="Two">
          <Button variant="primary">Plan</Button>
          <Button variant="primary">Plan with AI</Button>
        </section>
      </>,
    );
    expect(primaryOverflow(container)).toEqual(["Two: Plan, Plan with AI"]);
  });
});
