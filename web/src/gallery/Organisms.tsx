import { useEffect, useState } from "react";
import { Link } from "react-router";
import { AuthHero } from "../ui/AuthHero";
import { Badge } from "../ui/Badge";
import { Button, IconButton } from "../ui/Button";
import { ChartFrame } from "../ui/chart/ChartFrame";
import { ColumnChart } from "../ui/chart/ColumnChart";
import { LineChart } from "../ui/chart/LineChart";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { ContextPanelContent, ContextPanelSlotContext } from "../ui/ContextPanelSlot";
import { DataList } from "../ui/DataList";
import { DataTable, type Column } from "../ui/DataTable";
import { Dialog } from "../ui/Dialog";
import { ErrorState, EmptyState } from "../ui/feedback";
import { SelectField, TextField } from "../ui/Field";
import { FilterBar, FilterCheck, FilterText } from "../ui/FilterBar";
import { FormDialog } from "../ui/FormDialog";
import { FormFooter } from "../ui/FormFooter";
import { Menu } from "../ui/Menu";
import { PageHeader } from "../ui/PageHeader";
import { Popover } from "../ui/Popover";
import { Tooltip } from "../ui/Tooltip";
import { UnsavedChangesGuard } from "../ui/unsaved";
import { Group, nothing, Part, Refresh, Specimen } from "./parts";
import type { Strings } from "./strings";

interface Row {
  id: string;
  name: string;
  state: "success" | "info" | "danger";
  tasks: number;
}
const ROWS: Row[] = [
  { id: "shop", name: "acme/shop", state: "success", tasks: 12 },
  { id: "api", name: "acme/payments-api", state: "info", tasks: 3 },
  { id: "site", name: "acme/site", state: "danger", tasks: 1 },
];
const HOUR = 3_600_000;
const VALUES = [2, 5, 3, 8, 6, 0, 4];
const LINE = [40, 44, 47, 55, 61, 70, 78];
/** Nothing is open: the same set on every render. */
const CLOSED: ReadonlySet<string> = new Set();

/** Every organism of web/src/ui (KIN-340): a part of a screen with its own behaviour. Dialogs open on a press. */
export function Organisms({ s }: { s: Strings }) {
  const [open, setOpen] = useState<"dialog" | "confirm" | "form" | null>(null);
  const [text, setText] = useState("");
  const [draft, setDraft] = useState("");
  const [only, setOnly] = useState(false);
  // The page headings shown here take the focus, as they do on a page; the gallery still opens at its top.
  useEffect(() => void (document.documentElement.scrollTop = 0), []);
  const columns: Column<Row>[] = [
    { key: "name", header: s.name, linkText: (r) => r.name, render: () => null, sortValue: (r) => r.name, className: "cell-main" },
    { key: "state", inList: "status", header: s.state, render: (r) => <Badge tone={r.state}>{s.states[r.state]}</Badge> },
    { key: "tasks", inList: "facts", header: s.tasks, render: (r) => r.tasks, sortValue: (r) => r.tasks },
  ];
  const table = { caption: s.projects, columns, rowKey: (r: Row) => r.id, rowHref: (r: Row) => `/${r.id}` };
  const details = { label: s.details, name: (r: Row) => r.name, render: () => <p>{s.body}</p> };
  const chart = { toggle: s.showData, caption: s.tasks, columns: [s.day, s.tasks] };
  const bars = VALUES.map((value, i) => ({ key: String(i), label: String(i + 1), value, text: String(value) }));
  const close = () => setOpen(null);
  return (
    <>
      <Group title={s.groups.content}>
        <Part name="PageHeader">
          <Specimen wide label={s.filled}>
            <PageHeader back={{ to: "/", label: s.projects }} title={s.value} status={<Badge tone="info">{s.states.info}</Badge>}
              secondary={<Button>{s.refresh}</Button>} action={<Button variant="primary">{s.create}</Button>}
              menu={{ label: s.more, items: [{ id: "c", label: s.copy, onSelect: nothing }] }} />
          </Specimen>
        </Part>
        <Part name="AuthHero">
          <Specimen wide label={s.rest}>
            <AuthHero title={s.welcome} />
          </Specimen>
          <Specimen wide label={s.invalid}>
            <AuthHero title={s.linkEnded} mark="error" />
          </Specimen>
        </Part>
        <Part name="DataTable">
          <Specimen wide label={s.filled}>
            <DataTable {...table} rows={ROWS} listBelow={0} initialSort={{ key: "name", dir: "asc" }} details={details} />
          </Specimen>
        </Part>
        <Part name="DataList">
          <Specimen wide label={s.narrow}>
            <DataList {...table} rows={ROWS} details={details} open={CLOSED} onToggle={nothing} />
          </Specimen>
        </Part>
        <Part name={`DataTable: ${s.loading}, ${s.empty}, ${s.invalid}`}>
          <Specimen wide label={s.loading}>
            <DataTable {...table} rows={undefined} />
          </Specimen>
          <Specimen wide label={s.empty}>
            <DataTable {...table} rows={[]} empty={<EmptyState level={4} mood="none" title={s.nothingYet} />} />
          </Specimen>
          <Specimen wide label={s.invalid}>
            <DataTable {...table} rows={undefined} error={<ErrorState message={s.reason} onRetry={nothing} />} />
          </Specimen>
        </Part>
        <Part name="ContextPanelContent">
          <Specimen wide label={s.rest}>
            <ContextPanelSlotContext value="page">
              <ContextPanelContent>
                <p>{s.body}</p>
              </ContextPanelContent>
            </ContextPanelSlotContext>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.input}>
        <Part name="FilterBar">
          <Specimen wide label={s.play}>
            <FilterBar label={s.filter} lead={<FilterText label={s.find} value={text} onChange={setText} />} active={only ? 1 : 0} onClear={() => setOnly(false)}>
              <SelectField label={s.state}><option>{s.states.info}</option></SelectField>
              <FilterCheck label={s.option} checked={only} onChange={setOnly} />
            </FilterBar>
          </Specimen>
        </Part>
        <Part name="FormFooter">
          <Specimen wide label={s.rest}>
            <FormFooter dirty={false} saving={false} label={s.save} />
          </Specimen>
          <Specimen wide label={s.changed}>
            <FormFooter dirty saving={false} label={s.save}><Button variant="ghost">{s.cancel}</Button></FormFooter>
          </Specimen>
          <Specimen wide label={s.busy}>
            <FormFooter dirty saving label={s.save} />
          </Specimen>
        </Part>
        <Part name="UnsavedChangesGuard">
          <Specimen wide label={s.typeAndLeave}>
            <UnsavedChangesGuard>
              <TextField label={s.name} value={draft} onChange={(e) => setDraft(e.target.value)} />
              <FormFooter dirty={draft !== ""} saving={false} label={s.save}>
                <Link className="tap-link" to="/other">{s.link}</Link>
              </FormFooter>
            </UnsavedChangesGuard>
          </Specimen>
        </Part>
        <Part name="Dialog, ConfirmDialog, FormDialog">
          <Specimen label="Dialog">
            <Button onClick={() => setOpen("dialog")}>{s.details}</Button>
          </Specimen>
          <Specimen label="ConfirmDialog">
            <Button variant="danger" onClick={() => setOpen("confirm")}>{s.remove}</Button>
          </Specimen>
          <Specimen label="FormDialog">
            <Button onClick={() => setOpen("form")}>{s.create}</Button>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.progress}>
        <Part name="ColumnChart">
          <Specimen wide label={s.filled}>
            <ColumnChart columns={bars} label={s.chart} data={chart} />
          </Specimen>
        </Part>
        <Part name="LineChart">
          <Specimen wide label={s.filled}>
            <LineChart points={LINE.map((percent, i) => ({ at: i * HOUR, percent }))} start={0} maxGap={2 * HOUR} label={s.chart} axis={["1", "7"]}
              guides={[{ percent: 80, label: "80%", tone: "warning" }]} describe={(i) => `${LINE[i]}%`} data={{ ...chart, rows: LINE.map((p, i) => [String(i + 1), `${p}%`]) }} />
          </Specimen>
        </Part>
        <Part name="ChartFrame">
          <Specimen wide label={s.empty}>
            <ChartFrame kind="line" label={s.nothingYet} axis={["1", "7"]} onPoint={nothing} data={{ ...chart, rows: [] }}>{null}</ChartFrame>
          </Specimen>
        </Part>
      </Group>

      {open === "dialog" && (
        <Dialog title={s.details} onClose={close} footer={<div className="dialog-actions"><Button onClick={close}>{s.cancel}</Button></div>}>
          <p>{s.body}</p>
          {/* KIN-432: the floating layers open inside the dialog and Escape closes only them (e2e/overlays.e2e.ts). */}
          <div className="row">
            <Menu label={s.more} items={[{ id: "r", label: s.refresh, onSelect: nothing }, { id: "d", label: s.remove, onSelect: nothing, danger: true }]} />
            <Popover label={s.columns} trigger={<Button>{s.columns}</Button>}>
              <Button>{s.showAll}</Button>
            </Popover>
            <Tooltip text={s.tipText}>
              <IconButton label={s.refresh} icon={<Refresh />} />
            </Tooltip>
          </div>
        </Dialog>
      )}
      {open === "confirm" && <ConfirmDialog title={s.removeAsk} text={s.body} confirmLabel={s.remove} cancelLabel={s.cancel} onConfirm={close} onCancel={close} />}
      {open === "form" && (
        <FormDialog title={s.create} saveLabel={s.save} dirty={draft !== ""} saving={false} onSubmit={close} onClose={close}>
          <TextField label={s.name} value={draft} onChange={(e) => setDraft(e.target.value)} />
        </FormDialog>
      )}
    </>
  );
}
