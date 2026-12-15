import { useState } from "react";
import { Badge } from "../ui/Badge";
import { Button } from "../ui/Button";
import { Checkbox, Radio } from "../ui/Choice";
import { Command } from "../ui/Command";
import { CopyButton } from "../ui/CopyButton";
import { DescriptionList } from "../ui/DescriptionList";
import { SelectField, TextAreaField, TextField } from "../ui/Field";
import { SecretField } from "../ui/SecretField";
import { FieldGroup } from "../ui/FieldGroup";
import { FilePicker, FileRow } from "../ui/FilePicker";
import { Breadcrumb, EmptyState, ErrorState, FormAlert, Loading } from "../ui/feedback";
import { Intro } from "../ui/Intro";
import { ItemAbout } from "../ui/ItemAbout";
import { Menu } from "../ui/Menu";
import { Meter } from "../ui/Meter";
import { PathChips } from "../ui/PathChips";
import { useNotify } from "../ui/notify";
import { Segmented } from "../ui/Segmented";
import { StatTile, StatTiles } from "../ui/StatTile";
import { Tabs } from "../ui/Tabs";
import { TechnicalDetails } from "../ui/TechnicalDetails";
import { Toolbar } from "../ui/Toolbar";
import { StepPanel, Steps } from "../ui/Wizard";
import { Group, nothing, Part, Specimen } from "./parts";
import type { Strings } from "./strings";

const COMMAND = "kindevai runner --server https://kindevai.example.com";

/** Every molecule of web/src/ui in every state (KIN-339): a few atoms that do one job together. */
export function Molecules({ s }: { s: Strings }) {
  const notify = useNotify();
  const [view, setView] = useState("list");
  const views = [{ value: "list", label: s.list }, { value: "board", label: s.board }];
  const steps = [{ id: "address", label: s.steps.address }, { id: "key", label: s.steps.key }, { id: "check", label: s.steps.check }] as const;
  return (
    <>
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
        <Part name="SelectField, TextAreaField">
          <Specimen wide label={s.hint}>
            <SelectField label={s.name} hint={s.placeholder}><option>{s.value}</option></SelectField>
          </Specimen>
          <Specimen wide label={s.invalid}>
            <TextAreaField label={s.description} rows={2} error={s.required} />
          </Specimen>
        </Part>
        <Part name="FieldGroup">
          <Specimen wide label={s.rest}>
            <FieldGroup legend={s.when}>
              <Radio checked onChange={nothing}>{s.always}</Radio>
              <Radio checked={false} onChange={nothing}>{s.schedule}</Radio>
            </FieldGroup>
          </Specimen>
          <Specimen wide label={s.invalid}>
            <FieldGroup legend={s.projects} hint={s.projectsHint} error={s.optionError}>
              <Checkbox checked={false} onChange={nothing}>{s.value}</Checkbox>
            </FieldGroup>
          </Specimen>
          <Specimen wide label="row">
            <FieldGroup layout="row" legend={s.when}>
              <Radio checked onChange={nothing}>{s.always}</Radio>
              <Radio checked={false} onChange={nothing}>{s.schedule}</Radio>
            </FieldGroup>
          </Specimen>
          <Specimen wide label="spaced">
            <FieldGroup layout="spaced" legend={s.projects}>
              <Checkbox checked onChange={nothing} hint={s.optionHint}>{s.option}</Checkbox>
              <Checkbox checked={false} onChange={nothing} hint={s.projectsHint}>{s.value}</Checkbox>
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
          <Specimen label="dotless">
            <Segmented label={s.view} dotless options={views} value={view} onChange={setView} />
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
      </Group>

      <Group title={s.groups.content}>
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
