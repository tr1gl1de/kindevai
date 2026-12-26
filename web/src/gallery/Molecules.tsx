import { useState, type ComponentProps } from "react";
import { useTranslation } from "react-i18next";
import { ActivityFold, FoldedOutput } from "../ui/ActivityFold";
import { ToolCallList } from "../ui/ToolCalls";
import type { ToolCalls } from "../api/types";
import { Section } from "../ui/Card";
import { DecisionCard } from "../ui/DecisionCard";
import { Badge } from "../ui/Badge";
import { Button } from "../ui/Button";
import { Checkbox, Radio, RadioGroup } from "../ui/Choice";
import { CodeBlock } from "../ui/CodeBlock";
import { Command } from "../ui/Command";
import { Composer, type ComposerAttachments } from "../ui/Composer";
import { ComboboxField } from "../ui/Combobox";
import { CopyButton } from "../ui/CopyButton";
import { DescriptionList } from "../ui/DescriptionList";
import { SelectField, TextAreaField, TextField } from "../ui/Field";
import { SecretField } from "../ui/SecretField";
import { Slider } from "../ui/Slider";
import { FieldGroup } from "../ui/FieldGroup";
import { FilePicker, FileRow } from "../ui/FilePicker";
import { Breadcrumb, EmptyState, ErrorState, FormAlert, Loading } from "../ui/feedback";
import { Disclosure } from "../ui/Disclosure";
import { Intro } from "../ui/Intro";
import { ItemAbout } from "../ui/ItemAbout";
import { LimitGauge } from "../ui/LimitGauge";
import { Markdown } from "../ui/Markdown";
import { Menu } from "../ui/Menu";
import { MessageActions } from "../ui/MessageActions";
import { Meter } from "../ui/Meter";
import { NotApplied } from "../ui/NotApplied";
import { PathChips } from "../ui/PathChips";
import { Popover } from "../ui/Popover";
import { RelationTree } from "../ui/RelationTree";
import { useNotify } from "../ui/notify";
import { Segmented } from "../ui/Segmented";
import { StatTile, StatTiles } from "../ui/StatTile";
import { Tabs } from "../ui/Tabs";
import { TechnicalDetails } from "../ui/TechnicalDetails";
import { Toolbar } from "../ui/Toolbar";
import { StepPanel, Steps } from "../ui/Wizard";
import { Group, nothing, Part, Specimen } from "./parts";
import type { Strings } from "./strings";

/** KIN-483: code long enough to fold (ui/syntax FOLD_LINES). */
const LONG_CODE = Array.from({ length: 40 }, (_, i) => `\tcase ${i}: // step ${i}\n\t\treturn "s${i}"`).slice(0, 20).join("\n");

/** A Slider that moves: the gallery shows a state, then lets it be played with. */
function PlaySlider({ initial, ...rest }: { initial: number } & Omit<ComponentProps<typeof Slider>, "value" | "onChange">) {
  const [value, setValue] = useState(initial);
  return <Slider {...rest} value={value} onChange={setValue} />;
}

/** A composer that keeps what is typed; sending clears it (KIN-429). */
function PlayComposer({ initial = "", ...rest }: { initial?: string } & Omit<ComponentProps<typeof Composer>, "value" | "onChange" | "onSend">) {
  const [value, setValue] = useState(initial);
  return <Composer {...rest} value={value} onChange={setValue} onSend={() => setValue("")} />;
}

const COMMAND = "kindevai runner --server https://kindevai.example.com";

/** Every molecule of web/src/ui in every state (KIN-339): a few atoms that do one job together. */
export function Molecules({ s }: { s: Strings }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const min = t("ui.units.minutes");
  const gb = (mb: number) => `${Math.round((mb / 1024) * 10) / 10} ${t("ui.units.gigabytes")}`;
  const [view, setView] = useState("list");
  const [when, setWhen] = useState<"always" | "schedule">("always");
  const [repo, setRepo] = useState<string>();
  const views = [{ value: "list", label: s.list }, { value: "board", label: s.board }];
  const files: ComposerAttachments = {
    onFiles: nothing,
    children: (
      <ul className="attachment-list">
        <FileRow name="notes.md" meta="4 kB" action={<Button size="sm" variant="ghost">{s.remove}</Button>} />
      </ul>
    ),
  };
  const decisionOptions = [{ id: "copy", label: s.decision.copy, detail: s.decision.copyDetail }, { id: "alter", label: s.decision.alter, detail: s.decision.alterDetail }];
  const linked = (n: number, title: "epic" | "plan" | "machine" | "report" | "part" | "docs") => ({ id: `APP-${n}`, title: s.relations[title], to: "/", state: s.states.neutral });
  const thisTask = { id: "APP-42", title: s.relations.self };
  const steps = [{ id: "address", label: s.steps.address }, { id: "key", label: s.steps.key }, { id: "check", label: s.steps.check }] as const;
  return (
    <>
      <Group title={s.chat.group}>
        <Part name="Composer">
          <Specimen wide label={s.empty}>
            <PlayComposer label={s.chat.composer} placeholder={s.chat.placeholder} hint={s.chat.hint} />
          </Specimen>
          <Specimen wide label={s.filled}>
            <PlayComposer label={s.chat.composer} initial={s.chat.draft} />
          </Specimen>
          <Specimen wide label={s.chat.streamingState}>
            <PlayComposer label={s.chat.composer} initial={s.chat.draft} streaming onStop={nothing} />
          </Specimen>
          <Specimen wide label={s.chat.effectState}>
            <PlayComposer label={s.chat.composer} placeholder={s.chat.placeholder} effect={<p>{s.chat.effect}</p>} sendLabel={s.chat.ask} />
          </Specimen>
          <Specimen wide label={s.chat.modesState}>
            <PlayComposer label={s.chat.composer} placeholder={s.chat.placeholder} hint={s.chat.effect} sendLabel={s.chat.ask} sendIcon effect={
              <Segmented label={s.chat.modesState} hideLegend fill className="gallery-composer-modes" value="ask" onChange={nothing} options={[{ value: "ask", label: s.chat.ask }, { value: "note", label: s.chat.instruct },
                { value: "stop", label: s.chat.interrupt, unavailable: s.chat.closed }]} />} />
          </Specimen>
          <Specimen wide label={s.chat.attachments}>
            <PlayComposer label={s.chat.composer} placeholder={s.chat.filesHint} attachments={files} />
          </Specimen>
        </Part>
        <Part name="MessageActions">
          <Specimen label={s.chat.question1}>
            <MessageActions text={s.chat.question} onEdit={nothing} />
          </Specimen>
          <Specimen label={s.chat.answer1}>
            <MessageActions text={s.chat.answer} onRetry={nothing} />
          </Specimen>
        </Part>
        <Part name="ActivityFold">
          <Specimen wide label={s.rest}>
            <ActivityFold title={s.chat.tools} summary={s.chat.toolsSummary} kind="tool" status="done" durationMs={4200} defaultOpen><FoldedOutput text={s.chat.toolsText} /></ActivityFold>
          </Specimen>
          <Specimen wide label={s.working}>
            <ActivityFold title={s.chat.thinking} summary={s.chat.thinkingSummary} status="running"><p>{s.chat.thinkingText}</p></ActivityFold>
          </Specimen>
        </Part>
        <Part name="ToolCalls">
          <Specimen wide label={s.rest}>
            <ToolCallList tools={galleryCalls(2)} />
          </Specimen>
          <Specimen wide label={s.working}>
            <ToolCallList tools={galleryCalls(5, true)} />
          </Specimen>
        </Part>
        <Part name="DecisionCard">
          <Specimen wide label={s.rest}>
            <DecisionCard heading={s.decision.heading} context={s.decision.step} question={s.decision.question} options={decisionOptions}
              recommended="copy" state="open" canAnswer onAnswer={nothing} status={<p>{s.decision.waits}</p>} />
          </Specimen>
          <Specimen wide label={s.decision.sending}>
            <DecisionCard heading={s.decision.heading} question={s.decision.question} options={decisionOptions} recommended="copy" state="open"
              canAnswer sending="alter" onAnswer={nothing} />
          </Specimen>
          <Specimen wide label={t("decisionCard.state_answered")}>
            <DecisionCard heading={s.decision.heading} context={s.decision.step} question={s.decision.question} options={decisionOptions}
              recommended="copy" state="answered" answer="alter" canAnswer={false} status={<p>{s.decision.answered}</p>} />
          </Specimen>
          <Specimen wide label={t("decisionCard.state_expired")}>
            <DecisionCard heading={s.decision.heading} question={s.decision.question} options={decisionOptions} state="expired" canAnswer={false}
              status={<p>{s.decision.expired}</p>} />
          </Specimen>
        </Part>
        <Part name="CodeBlock">
          <Specimen wide label={s.rest}>
            <div className="md">
              <CodeBlock language="sh" code={s.chat.code} />
            </div>
          </Specimen>
          <Specimen wide label={s.chat.longCode}>
            <div className="md">
              <CodeBlock language="go" code={LONG_CODE} />
            </div>
          </Specimen>
        </Part>
        <Part name="Markdown">
          <Specimen wide label={s.rest}>
            <Markdown text={s.markdown} />
          </Specimen>
          <Specimen wide label="inline">
            <Markdown inline text={s.markdownInline} />
          </Specimen>
        </Part>
      </Group>
      <Group title={s.groups.content}>
        <Part name="PathChips">
          <Specimen wide label={s.rest}>
            <PathChips label={s.name} items={["internal/login/**", "internal/session/**", "cmd/api/main.go", "go.mod", "go.sum"]} />
          </Specimen>
          <Specimen wide label={s.few}>
            <PathChips label={s.name} items={["go", "docker"]} />
          </Specimen>
        </Part>
      </Group>
      <Group title={s.groups.input}>
        <Part name="SecretField">
          <Specimen wide label={s.filled}>
            <SecretField label={s.name} defaultValue={s.value} />
          </Specimen>
        </Part>
        <Part name="TextField">
          <Specimen wide label={s.filled}>
            <TextField label={s.name} defaultValue={s.value} />
          </Specimen>
          <Specimen wide label={s.hint}>
            <TextField label={s.name} hint={s.placeholder} />
          </Specimen>
          <Specimen wide label={s.invalid}>
            <TextField label={s.name} error={s.required} />
          </Specimen>
          <Specimen wide label={s.disabled}>
            <TextField label={s.name} defaultValue={s.value} disabled />
          </Specimen>
        </Part>
        <Part name="Slider">
          <Specimen wide label={s.rest}>
            <PlaySlider label={s.timeout} unit={min} min={1} max={60} initial={10} defaultValue={10} />
          </Specimen>
          <Specimen wide label={s.changed}>
            <PlaySlider label={s.timeout} unit={min} min={1} max={60} initial={25} defaultValue={10} hint={s.placeholder} />
          </Specimen>
          <Specimen wide label={s.marker}>
            <PlaySlider label={s.outputLimit} unit={t("ui.units.megabytes")} min={256} max={8192} step={256} initial={2048} defaultValue={2048} valueText={gb} marker={{ value: 1300, label: s.inUse }} />
          </Specimen>
          <Specimen wide label={s.presets}>
            <PlaySlider label={s.timeout} unit={min} min={1} max={60} initial={15} defaultValue={10} presets={[5, 10, 15, 30, 60].map((v) => ({ value: v, label: `${v} ${min}` }))} />
          </Specimen>
          <Specimen wide label={`${s.invalid}, ${s.working}`}>
            <PlaySlider label={s.timeout} unit={min} min={1} max={60} initial={25} defaultValue={10} error={s.reason} pending />
          </Specimen>
          <Specimen wide label={s.disabled}>
            <Slider label={s.timeout} unit={min} min={1} max={60} value={30} defaultValue={10} onChange={nothing} disabled />
          </Specimen>
          <Specimen label={s.phone}>
            <div className="gallery-phone">
              <PlaySlider label={s.timeout} unit={min} min={1} max={60} initial={25} defaultValue={10} marker={{ value: 12, label: s.inUse }} presets={[5, 15, 30].map((v) => ({ value: v, label: `${v} ${min}` }))} />
            </div>
          </Specimen>
        </Part>
        <Part name="ComboboxField">
          <Specimen wide label={s.play}>
            <ComboboxField label={s.repository} hint={s.repositoryHint} value={repo} onValueChange={setRepo} placeholder={s.chooseRepository}
              searchLabel={s.findRepository} emptyText={s.noRepository}
              options={["acme/shop", "acme/site", "acme/docs", "acme/mobile", "acme/infra", "acme/old"].map((r, i) => ({ value: r, label: r, hint: i === 1 ? s.mainRepository : undefined, disabled: i === 5 }))} />
          </Specimen>
          <Specimen wide label={s.invalid}>
            <ComboboxField label={s.repository} error={s.optionError} value={undefined} onValueChange={nothing} placeholder={s.chooseRepository}
              searchLabel={s.findRepository} emptyText={s.noRepository} options={[{ value: "acme/shop", label: "acme/shop" }]} />
          </Specimen>
        </Part>
        <Part name="SelectField, TextAreaField">
          <Specimen wide label={s.hint}>
            <SelectField label={s.name} hint={s.placeholder}><option>{s.value}</option></SelectField>
          </Specimen>
          <Specimen wide label={s.invalid}>
            <TextAreaField label={s.description} rows={2} error={s.required} />
          </Specimen>
        </Part>
        <Part name="FieldGroup, RadioGroup">
          <Specimen wide label={s.rest}>
            <RadioGroup legend={s.when} value={when} onValueChange={setWhen}>
              <Radio value="always">{s.always}</Radio>
              <Radio value="schedule">{s.schedule}</Radio>
            </RadioGroup>
          </Specimen>
          <Specimen wide label={s.invalid}>
            <FieldGroup legend={s.projects} hint={s.projectsHint} error={s.optionError}>
              <Checkbox checked={false} onCheckedChange={nothing}>{s.value}</Checkbox>
            </FieldGroup>
          </Specimen>
          <Specimen wide label="row">
            <RadioGroup layout="row" legend={s.when} value="always" onValueChange={nothing}>
              <Radio value="always">{s.always}</Radio>
              <Radio value="schedule">{s.schedule}</Radio>
            </RadioGroup>
          </Specimen>
          <Specimen wide label="spaced">
            <FieldGroup layout="spaced" legend={s.projects}>
              <Checkbox checked onCheckedChange={nothing} hint={s.optionHint}>{s.option}</Checkbox>
              <Checkbox checked={false} onCheckedChange={nothing} hint={s.projectsHint}>{s.value}</Checkbox>
            </FieldGroup>
          </Specimen>
        </Part>
        <Part name="FilePicker, FileRow">
          <Specimen wide label={s.empty}>
            <FilePicker label={s.choose} hint={s.chooseHint} onFiles={nothing} />
          </Specimen>
          <Specimen wide label={s.disabled}>
            <FilePicker label={s.choose} hint={s.chooseHint} disabled onFiles={nothing} />
          </Specimen>
          <Specimen wide label={`${s.working}, ${s.done}, ${s.invalid}`}>
            <FilePicker label={s.choose} hint={s.chooseHint} onFiles={nothing}>
              <ul className="attachment-list">
                <FileRow name="plan.pdf" meta="1.2 MB" progress={{ value: 0.6, label: s.upload, active: true }} />
                <FileRow name="notes.md" meta="4 kB" action={<Button size="sm" variant="ghost">{s.remove}</Button>} />
                <FileRow name="dump.sql" meta="240 MB" error={s.tooLarge} />
              </ul>
            </FilePicker>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.choice}>
        <Part name="Segmented">
          <Specimen label={s.play}>
            <Segmented label={s.view} options={views} value={view} onChange={setView} />
          </Specimen>
          <Specimen label={s.disabled}>
            <Segmented label={s.view} options={[views[0]!, { ...views[1]!, disabled: true }]} value="list" onChange={nothing} />
          </Specimen>
          <Specimen label={s.unavailable}>
            <Segmented label={s.view} options={[views[0]!, { ...views[1]!, unavailable: s.chat.closed }]} value="list" onChange={nothing} />
          </Specimen>
          <Specimen label={s.legendHidden}>
            <Segmented label={s.view} hideLegend options={views} value={view} onChange={setView} />
          </Specimen>
        </Part>
        <Part name="Tabs">
          <Specimen wide label={s.play}>
            <Tabs label={s.view} tabs={[{ id: "list", label: s.list, content: <p>{s.body}</p> }, { id: "board", label: s.board, content: <p>{s.muted}</p> }]} />
          </Specimen>
        </Part>
        <Part name="Menu">
          <Specimen label={s.play}>
            <Menu label={s.more} items={[{ id: "r", label: s.refresh, onSelect: nothing }, { id: "c", label: s.copy, onSelect: nothing, disabled: true }, { id: "d", label: s.remove, onSelect: nothing, danger: true }]} />
          </Specimen>
        </Part>
        <Part name="Popover">
          <Specimen label={s.play}>
            <Popover label={s.columns} trigger={<Button>{s.columns}</Button>}>
              <Button>{s.showAll}</Button>
            </Popover>
          </Specimen>
        </Part>
        <Part name="Toolbar">
          <Specimen wide label={s.rest}>
            <Toolbar label={s.more}>
              <Button>{s.refresh}</Button>
              <Button>{s.copy}</Button>
            </Toolbar>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.progress}>
        <Part name="Steps, StepPanel">
          <Specimen wide label={s.rest}>
            <Steps label={s.stepsLabel} steps={steps} current="key" doneText={s.done} />
          </Specimen>
          <Specimen wide label={s.filled}>
            <StepPanel title={s.steps.key} focus={false} footer={<div className="form-actions"><Button variant="primary">{s.save}</Button></div>}>
              <p>{s.body}</p>
            </StepPanel>
          </Specimen>
        </Part>
        <Part name="Meter">
          {([["ok", 42], ["warning", 84], ["danger", 97], ["muted", null]] as const).map(([tone, value]) => (
            <Specimen wide key={tone} label={tone}>
              <Meter label={s.disk} value={value} valueText={value === null ? s.unknown : `${value}%`} tone={tone}>{tone === "ok" && s.muted}</Meter>
            </Specimen>
          ))}
          <Specimen wide label={s.working}>
            <Meter label={s.disk} value={60} valueText="60%" tone="ok" active />
          </Specimen>
          <Specimen wide label="planned">
            <Meter label={s.disk} value={60} valueText="60%" tone="ok" planned />
          </Specimen>
          <Specimen wide label="compact">
            <Meter size="compact" label={s.disk} value={60} valueText="60%" tone="ok" />
          </Specimen>
          <Specimen label="mini">
            <Meter size="mini" label={s.disk} value={60} valueText="60%" tone="ok" />
          </Specimen>
          <Specimen wide label="bar">
            <Meter size="bar" label={s.disk} value={60} valueText="60%" tone="ok" />
          </Specimen>
        </Part>
        <Part name="LimitGauge">
          <Specimen wide label="ok">
            <LimitGauge label={s.perHour} value={12} limit={60} />
          </Specimen>
          <Specimen wide label="warning">
            <LimitGauge label={s.memory} value={6.9} limit={8} unit={t("ui.units.gigabytes")}>{s.muted}</LimitGauge>
          </Specimen>
          <Specimen wide label="danger">
            <LimitGauge label={s.memory} value={8} limit={8} unit={t("ui.units.gigabytes")} />
          </Specimen>
          <Specimen wide label={s.over}>
            <LimitGauge label={s.outputLimit} value={2600} limit={2048} format={gb} />
          </Specimen>
          <Specimen wide label={s.unknown}>
            <LimitGauge label={s.memory} value={null} limit={8} unit={t("ui.units.gigabytes")} />
          </Specimen>
          <Specimen wide label={s.noLimit}>
            <LimitGauge label={s.memory} value={3} limit={0} unit={t("ui.units.gigabytes")} />
          </Specimen>
          <Specimen label={s.phone}>
            <div className="gallery-phone">
              <LimitGauge size="compact" label={s.perHour} value={50} limit={60} />
            </div>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.content}>
        <Part name="RelationTree">
          <Specimen wide label={s.rest}>
            <RelationTree self={thisTask} parent={{ ...linked(12, "epic"), tone: "info", state: s.states.info }} blockedBy={[{ ...linked(31, "plan"), tone: "success", state: s.states.success }, { ...linked(33, "machine"), tone: "danger", state: s.states.danger }]}
              blocks={[{ ...linked(45, "report"), tone: "warning", state: s.states.warning }]} subtasks={Array.from({ length: 8 }, (_, i) => linked(50 + i, "part"))} related={[linked(27, "docs")]} />
          </Specimen>
          <Specimen label={s.relations.phone}>
            <div className="gallery-phone">
              <RelationTree self={thisTask} blockedBy={[{ ...linked(33, "machine"), tone: "danger", state: s.states.danger }]} blocks={[linked(45, "report")]} />
            </div>
          </Specimen>
        </Part>
        <Part name="NotApplied">
          <Specimen wide label={s.invalid}>
            <NotApplied q={{ notApplied: true, error: new Error(s.reason), refetch: nothing }} />
          </Specimen>
        </Part>
        <Part name="DescriptionList">
          <Specimen wide label={s.filled}>
            <DescriptionList items={[
              { label: s.name, value: s.value },
              { label: s.state, value: <Badge tone="success">{s.states.success}</Badge> },
              { label: s.code, value: "SHA256:9f2c4a7e1b", mono: true },
            ]} />
          </Specimen>
        </Part>
        <Part name="Command, CopyButton">
          <Specimen wide label={s.rest}>
            <Command command={COMMAND} copyLabel={s.copy} failedHint={s.copyFailed} />
          </Specimen>
          <Specimen label="primary">
            <CopyButton text={COMMAND} label={s.copy} failedHint={s.copyFailed} variant="primary" />
          </Specimen>
        </Part>
        <Part name="StatTile">
          <Specimen wide label={s.filled}>
            <StatTiles>
              <StatTile label={s.done} value="12" delta={{ text: "+3", vs: s.vs, dir: 1, tone: "good" }} />
              <StatTile label={s.states.danger} value="4" delta={{ text: "+1", vs: s.vs, dir: 1, tone: "bad" }} />
              <StatTile label={s.states.info} value="2" delta={{ text: s.same, vs: s.vs, dir: 0, tone: "neutral" }} />
              <StatTile label={s.time} value={s.nothingYet} words />
            </StatTiles>
          </Specimen>
        </Part>
        <Part name="ItemAbout">
          <Specimen wide label={s.filled}>
            <ItemAbout itemKey="SHOP-12">
              <span>{s.value}</span>
              <Badge tone="info">{s.states.info}</Badge>
            </ItemAbout>
          </Specimen>
        </Part>
        <Part name="Disclosure">
          <Specimen wide label={s.rest}>
            <div>
              <Disclosure title={s.details}>
                <p>{s.body}</p>
              </Disclosure>
              <Disclosure variant="technical" title={s.details}>
                <p className="muted small">{s.muted}</p>
              </Disclosure>
            </div>
          </Specimen>
          <Specimen wide label={s.value}>
            <div className="card disclosure-group">
              <Disclosure variant="section" title={s.details} meta={s.value}>
                <p>{s.body}</p>
              </Disclosure>
              <Disclosure variant="section" title={s.details} meta={<Badge tone="info">{s.states.info}</Badge>} defaultOpen>
                <p>{s.body}</p>
              </Disclosure>
            </div>
          </Specimen>
          {/* KIN-643: blocks of a page that fold, rows of one surface (ui/Card `Section`). */}
          <Specimen wide label={s.filled}>
            <div className="section-stack">
              <Section title={s.details} fold={{ summary: s.value }}>
                <p>{s.body}</p>
              </Section>
              <Section title={s.details} fold={{ summary: <Badge tone="warning">{s.states.info}</Badge>, defaultOpen: true }}>
                <p>{s.body}</p>
              </Section>
            </div>
          </Specimen>
        </Part>
        <Part name="Intro">
          <Specimen wide label={s.rest}>
            <div>
              <Intro text={s.body} more={s.muted} />
            </div>
          </Specimen>
        </Part>
        <Part name="TechnicalDetails">
          <Specimen wide label={s.rest}>
            <div>
              <TechnicalDetails>waiting for a runner: no online runner of this project has a permitted CLI</TechnicalDetails>
            </div>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.state}>
        <Part name="Loading, EmptyState">
          <Specimen wide label={s.loading}>
            <Loading label="" />
          </Specimen>
          <Specimen wide label={s.empty}>
            <EmptyState level={4} title={s.nothingYet} action={<Button variant="primary">{s.create}</Button>}>
              <p>{s.body}</p>
            </EmptyState>
          </Specimen>
          <Specimen wide label='mood="none"'>
            <EmptyState level={4} mood="none" title={s.nothingYet} />
          </Specimen>
        </Part>
        <Part name="ErrorState, FormAlert">
          <Specimen wide label={s.invalid}>
            <ErrorState message={s.reason} onRetry={nothing} back={{ to: "/", label: s.link }} />
          </Specimen>
          <Specimen wide label="FormAlert">
            <FormAlert message={s.required} />
          </Specimen>
        </Part>
        <Part name="notify, Breadcrumb">
          <Specimen label={s.play}>
            <Button onClick={() => notify(s.saved)}>{s.save}</Button>
          </Specimen>
          <Specimen label={s.withAction}>
            <Button onClick={() => notify(s.removed, { action: { label: s.undo, run: nothing } })}>{s.remove}</Button>
          </Specimen>
          <Specimen label="Breadcrumb">
            <Breadcrumb back={{ to: "/", label: s.projects }} />
          </Specimen>
        </Part>
      </Group>
    </>
  );
}

/** A turn's tool calls as a CLI reports them (KIN-497): commands and paths are data, not interface words. */
function galleryCalls(n: number, running = false): ToolCalls {
  const at = "2026-12-01T09:00:00Z";
  const all: ToolCalls["calls"] = [
    { tool: "Read", summary: "docs/plan.md", input: '{"file_path":"docs/plan.md"}', output: "# Plan\n1. Retry with RetryAfter", status: "done", at, durationMs: 120 },
    { tool: "Grep", summary: "RetryAfter", input: '{"pattern":"RetryAfter","path":"internal"}', output: "internal/alerts/send.go:42", status: "done", at, durationMs: 340 },
    { tool: "Edit", summary: "internal/alerts/send.go", input: '{"file_path":"internal/alerts/send.go"}', status: "done", at, durationMs: 90 },
    { tool: "Bash", summary: "go vet ./internal/alerts/...", input: '{"command":"go vet ./internal/alerts/..."}', output: "exit status 1", status: "failed", at, durationMs: 2100 },
    { tool: "Bash", summary: "go test ./internal/alerts/...", input: '{"command":"go test ./internal/alerts/..."}', status: "running", at },
  ];
  const calls = all.slice(0, n);
  return { calls: running ? calls : calls.map((c) => (c.status === "running" ? { ...c, status: "done", durationMs: 4200 } : c)) };
}
