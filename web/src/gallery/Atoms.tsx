import { useState, type ReactNode } from "react";
import { Avatar } from "../ui/Avatar";
import { Badge, LevelBadge } from "../ui/Badge";
import { BrandLogo } from "../ui/BrandLogo";
import { BareButton, Button, IconButton, type ButtonVariant } from "../ui/Button";
import { Card } from "../ui/Card";
import { Chip } from "../ui/Chip";
import { Checkbox, Radio, RadioGroup, Switch } from "../ui/Choice";
import { CliText, Name } from "../ui/CliText";
import { Comb } from "../ui/Comb";
import { ExternalLink } from "../ui/ExternalLink";
import { FieldError } from "../ui/FieldError";
import { Figure } from "../ui/Figure";
import { Icon } from "../ui/Icon";
import { boardIcon, warningIcon } from "../ui/icons";
import { Input, Select, TextArea } from "../ui/Input";
import { Kibi } from "../ui/Kibi";
import { Progress } from "../ui/Progress";
import { RelativeTime } from "../ui/RelativeTime";
import { RelationCount } from "../ui/RelationCount";
import { Skeleton } from "../ui/Skeleton";
import { Spinner } from "../ui/Spinner";
import { STAGES, StageTrack } from "../ui/StageTrack";
import { Tag } from "../ui/Tag";
import { Tooltip } from "../ui/Tooltip";
import { Group, nothing, Part, Refresh, SHOWN, Specimen } from "./parts";
import type { Strings } from "./strings";

/** The states of a row and of a segment: its label in strings.ts, whether it is the chosen one, what is drawn on it. */
const PLACES = [["rest", false, undefined], ["hover", false, "hover"], ["focus", false, "focus-visible"], ["chosen", true, undefined], ["chosenHover", true, "hover"], ["chosenFocus", true, "focus-visible"]] as const;

const VARIANTS: readonly ButtonVariant[] = ["primary", "secondary", "ghost", "danger"];
/** Every atom of web/src/ui in every state (KIN-333). */
export function Atoms({ s }: { s: Strings }) {
  const [on, setOn] = useState(true);
  const [ask, setAsk] = useState(false);
  const [done, setDone] = useState(false);
  const [count, setCount] = useState(3);
  const [recent] = useState(() => new Date(Date.now() - 3 * 60_000).toISOString());
  return (
    <>
      <Group title={s.groups.actions}>
        {VARIANTS.map((v) => (
          <Part key={v} name={`Button ${v}`}>
            {SHOWN.map(([label, show]) => (
              <Specimen key={label} label={s[label]}>
                <Button variant={v} data-show={show}>{v === "danger" ? s.remove : v === "primary" ? s.save : s.cancel}</Button>
              </Specimen>
            ))}
            <Specimen label={s.disabled}>
              <Button variant={v} disabled>{v === "danger" ? s.remove : v === "primary" ? s.save : s.cancel}</Button>
            </Specimen>
            <Specimen label={s.busy}>
              <Button variant={v} loading loadingText={s.saving}>{s.save}</Button>
            </Specimen>
            <Specimen label={s.small}>
              <Button variant={v} size="sm">{v === "danger" ? s.remove : v === "primary" ? s.save : s.cancel}</Button>
            </Specimen>
          </Part>
        ))}
        <Part name="Button icon, done">
          <Specimen label={s.icon}>
            <Button icon={<Refresh />}>{s.refresh}</Button>
          </Specimen>
          <Specimen label={s.done}>
            <Button icon={<Refresh />} done>{s.refresh}</Button>
          </Specimen>
          <Specimen label={s.play}>
            <Button icon={<Refresh />} done={done} onClick={() => setDone(!done)}>{s.copy}</Button>
          </Specimen>
        </Part>
        <Part name="Button ghost, aria-pressed">
          <Specimen label={s.inText}>
            <span className="row"><span>{s.cardText}</span><Button variant="ghost" size="sm">{s.refresh}</Button></span>
          </Specimen>
          <Specimen label={s.off}>
            <Button aria-pressed={false}>{s.view}</Button>
          </Specimen>
          <Specimen label={s.on}>
            <Button aria-pressed>{s.view}</Button>
          </Specimen>
          <Specimen label={s.on}>
            <IconButton label={s.view} icon={<Icon of={boardIcon} />} aria-pressed />
          </Specimen>
        </Part>
        <Part name="IconButton">
          {SHOWN.map(([label, show]) => (
            <Specimen key={label} label={s[label]}>
              <IconButton label={s.refresh} icon={<Refresh />} data-show={show} />
            </Specimen>
          ))}
          <Specimen label={s.disabled}>
            <IconButton label={s.refresh} icon={<Refresh />} disabled />
          </Specimen>
          <Specimen label={s.busy}>
            <IconButton label={s.refresh} icon={<Refresh />} loading />
          </Specimen>
        </Part>
        <Part name="BareButton">
          {SHOWN.map(([label, show]) => (
            <Specimen key={label} label={s[label]}>
              <BareButton className="user-menu-button" data-show={show}>{s.agent}</BareButton>
            </Specimen>
          ))}
        </Part>
        <Part name="a, ExternalLink">
          <Specimen label={s.rest}>
            <a className="tap-link" href="#link">{s.link}</a>
          </Specimen>
          <Specimen label={s.focus}>
            <a className="tap-link" href="#link" data-show="focus-visible">{s.link}</a>
          </Specimen>
          <Specimen label="ExternalLink">
            <ExternalLink className="tap-link" href="https://example.com/">{s.external}</ExternalLink>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.choice}>
        <Part name="Segmented">
          {PLACES.map(([label, chosen, show]) => (
            <Specimen key={label} label={s[label]}>
              <SegmentSpecimen chosen={chosen} show={show} name={s[label]} words={[s.option, s.mute]} />
            </Specimen>
          ))}
          <Specimen label={s.disabled}>
            <SegmentSpecimen chosen={false} disabled name={s.disabled} words={[s.option, s.mute]} />
          </Specimen>
        </Part>
        <Part name="Row of a list (.nav-list)">
          {PLACES.map(([label, chosen, show]) => (
            <Specimen key={label} wide label={s[label]}>
              <ul className="nav-list gallery-rows">
                <li>
                  <a href="#row" aria-current={chosen ? "location" : undefined} data-show={show}>
                    <span>{s.option}</span>
                    <span className="tiny muted">{s.value}</span>
                  </a>
                </li>
              </ul>
            </Specimen>
          ))}
        </Part>
        {(["Checkbox", "Radio"] as const).map((name) => {
          return (
            <Part key={name} name={name}>
              {name === "Checkbox" && (
                <Specimen label={s.play}>
                  <Checkbox checked={ask} onCheckedChange={setAsk}>{s.option}</Checkbox>
                </Specimen>
              )}
              <Specimen label={s.off}>
                <ChoiceSpecimen kind={name} checked={false}>{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.on}>
                <ChoiceSpecimen kind={name} checked>{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.focus}>
                <ChoiceSpecimen kind={name} checked data-show="focus-visible">{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.disabled}>
                <ChoiceSpecimen kind={name} checked disabled>{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.busy}>
                <ChoiceSpecimen kind={name} checked busy>{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.hint}>
                <ChoiceSpecimen kind={name} checked hint={s.optionHint}>{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.invalid}>
                <ChoiceSpecimen kind={name} checked={false} error={s.optionError}>{s.option}</ChoiceSpecimen>
              </Specimen>
              <Specimen label={s.note}>
                <ChoiceSpecimen kind={name} checked note={s.optionHint}>{s.option}</ChoiceSpecimen>
              </Specimen>
            </Part>
          );
        })}
        <Part name="Switch">
          <Specimen label={s.play}>
            <Switch checked={on} onCheckedChange={setOn}>{s.mute}</Switch>
          </Specimen>
          <Specimen label={s.off}>
            <Switch checked={false} onCheckedChange={nothing}>{s.mute}</Switch>
          </Specimen>
          <Specimen label={s.focus}>
            <Switch checked onCheckedChange={nothing} data-show="focus-visible">{s.mute}</Switch>
          </Specimen>
          <Specimen label={s.disabled}>
            <Switch checked disabled>{s.mute}</Switch>
          </Specimen>
          <Specimen label={s.busy}>
            <Switch checked busy>{s.mute}</Switch>
          </Specimen>
          <Specimen label={s.hint}>
            <Switch checked onCheckedChange={nothing} hint={s.optionHint}>{s.mute}</Switch>
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.input}>
        <Part name="Input">
          <Specimen wide label={s.empty}>
            <Input aria-label={s.name} placeholder={s.placeholder} />
          </Specimen>
          <Specimen wide label={s.filled}>
            <Input aria-label={s.name} defaultValue={s.value} />
          </Specimen>
          <Specimen wide label={s.hover}>
            <Input aria-label={s.name} defaultValue={s.value} data-show="hover" />
          </Specimen>
          <Specimen wide label={s.focus}>
            <Input aria-label={s.name} defaultValue={s.value} data-show="focus-visible" />
          </Specimen>
          <Specimen wide label={s.disabled}>
            <Input aria-label={s.name} defaultValue={s.value} disabled />
          </Specimen>
          <Specimen wide label={s.invalid}>
            <Input aria-label={s.name} invalid />
          </Specimen>
        </Part>
        <Part name="FieldError">
          <Specimen wide label={s.invalid}>
            <FieldError>{s.optionError}</FieldError>
          </Specimen>
        </Part>
        <Part name="Select">
          <Specimen wide label={s.filled}>
            <Select aria-label={s.name}><option>{s.value}</option></Select>
          </Specimen>
          <Specimen wide label={s.focus}>
            <Select aria-label={s.name} data-show="focus-visible"><option>{s.value}</option></Select>
          </Specimen>
          <Specimen wide label={s.disabled}>
            <Select aria-label={s.name} disabled><option>{s.value}</option></Select>
          </Specimen>
          <Specimen wide label={s.invalid}>
            <Select aria-label={s.name} invalid><option>{s.value}</option></Select>
          </Specimen>
        </Part>
        <Part name="TextArea">
          <Specimen wide label={s.filled}>
            <TextArea aria-label={s.name} rows={2} defaultValue={s.text} />
          </Specimen>
          <Specimen wide label={s.focus}>
            <TextArea aria-label={s.name} rows={2} defaultValue={s.text} data-show="focus-visible" />
          </Specimen>
          <Specimen wide label={s.disabled}>
            <TextArea aria-label={s.name} rows={2} defaultValue={s.text} disabled />
          </Specimen>
          <Specimen wide label={s.invalid}>
            <TextArea aria-label={s.name} rows={2} invalid />
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.state}>
        <Part name="Badge">
          {(["neutral", "info", "success", "warning", "danger"] as const).map((tone) => (
            <Specimen key={tone} label={tone}>
              <Badge tone={tone}>{s.states[tone]}</Badge>
            </Specimen>
          ))}
          <Specimen label="accent">
            <Badge accent>{s.agent}</Badge>
          </Specimen>
        </Part>
        <Part name="Tag">
          <Specimen label={s.rest}>
            <Tag color="#2563eb">{s.value}</Tag>
          </Specimen>
          <Specimen label={s.empty}>
            <Tag>{s.value}</Tag>
          </Specimen>
        </Part>
        <Part name="Tooltip">
          <Specimen label={s.pointOrTab}>
            <Tooltip text={s.tipText}>
              <IconButton label={s.refresh} icon={<Refresh />} />
            </Tooltip>
          </Specimen>
        </Part>
        <Part name="Chip">
          <Specimen label={s.rest}>
            <Chip>{s.value}</Chip>
          </Specimen>
          <Specimen label="code">
            <Chip code>internal/login/**</Chip>
          </Specimen>
          <Specimen label={s.icon}>
            <Chip code icon={warningIcon} missing>docker</Chip>
          </Specimen>
        </Part>
        <Part name="LevelBadge">
          {(["info", "ok", "warning", "high", "critical"] as const).map((level) => (
            <Specimen key={level} label={level}>
              <LevelBadge level={level}>{s.levels[level]}</LevelBadge>
            </Specimen>
          ))}
        </Part>
        <Part name="Avatar">
          <Specimen label={s.small}>
            <Avatar name="anna.k" size="sm" />
          </Specimen>
          <Specimen label={s.rest}>
            <Avatar name="owner" />
          </Specimen>
          <Specimen label="lg">
            <Avatar name="иван-петров" size="lg" />
          </Specimen>
          <Specimen label={s.agent}>
            <Avatar name="agent" size="sm" accent />
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.progress}>
        <Part name="StageTrack">
          <Specimen wide label={s.working}><StageTrack at="work" /></Specimen>
          <Specimen wide label={s.states.warning}><StageTrack at="approval" state="needsYou" /></Specimen>
          <Specimen wide label={s.states.danger}><StageTrack at="work" state="failed" /></Specimen>
          <Specimen wide label={s.relations.stopped}><StageTrack at="review" state="stopped" /></Specimen>
          <Specimen wide label={s.done}><StageTrack at="done" /></Specimen>
          <Specimen label={s.relations.phone}><div className="gallery-phone"><StageTrack at="approval" state="needsYou" /></div></Specimen>
        </Part>
        <Part name="StageTrack compact">
          {STAGES.map((at) => <Specimen key={at} label={s.rest}><StageTrack compact at={at} /></Specimen>)}
          <Specimen label={s.states.warning}><StageTrack compact at="approval" state="needsYou" /></Specimen>
          <Specimen label={s.states.danger}><StageTrack compact at="work" state="failed" /></Specimen>
          <Specimen label={s.relations.stopped}><StageTrack compact at="review" state="stopped" /></Specimen>
          <Specimen label={s.done}><StageTrack compact at="done" /></Specimen>
        </Part>
        <Part name="RelationCount">
          <Specimen label={s.rest}><RelationCount parent blockedBy={2} blocks={1} subtasks={{ done: 1, total: 3 }} /></Specimen>
        </Part>
        <Part name="Progress">
          <Specimen wide label={s.working}>
            <Progress aria-label={s.upload} value={0.6} active />
          </Specimen>
          <Specimen wide label={s.rest}>
            <Progress aria-label={s.upload} value={0.6} />
          </Specimen>
          <Specimen wide label={s.done}>
            <Progress aria-label={s.upload} value={1} />
          </Specimen>
          <Specimen wide label={s.unknown}>
            <Progress aria-label={s.upload} value={null} aria-valuetext={s.unknown} />
          </Specimen>
        </Part>
        <Part name="Spinner, Skeleton">
          <Specimen label={s.small}>
            <Spinner size="sm" />
          </Specimen>
          <Specimen label={s.rest}>
            <Spinner />
          </Specimen>
          <Specimen wide label={s.loading}>
            <Skeleton lines={3} />
          </Specimen>
        </Part>
      </Group>

      <Group title={s.groups.content}>
        <Part name="h3, p, .muted">
          <Specimen wide label={s.rest}>
            <div>
              <h4>{s.heading}</h4>
              <p>{s.body}</p>
              <p className="muted">{s.muted}</p>
              <hr />
            </div>
          </Specimen>
        </Part>
        <Part name="kbd, code, CliText, Name">
          <Specimen label={s.key}>
            <kbd>Ctrl K</kbd>
          </Specimen>
          <Specimen label={s.code}>
            <code>main.go:42</code>
          </Specimen>
          <Specimen label="CliText">
            <CliText>kindevai runner --server https://kindevai.example.com</CliText>
          </Specimen>
          <Specimen label="Name">
            <Name>acme-payments/checkout-web</Name>
          </Specimen>
        </Part>
        <Part name="Icon, RelativeTime">
          {([14, 16, 20, 24, 32] as const).map((size) => (
            <Specimen key={size} label={`${size} px`}>
              <Icon of={boardIcon} size={size} />
            </Specimen>
          ))}
          <Specimen label={s.time}>
            <RelativeTime iso={recent} />
          </Specimen>
        </Part>
      </Group>

      <Group title={`${s.groups.surface}, ${s.groups.brand.toLowerCase()}`}>
        <Card title={s.card} headingLevel={3} actions={<Button size="sm">{s.refresh}</Button>} footer={<Button>{s.save}</Button>}>
          <p>{s.cardText}</p>
        </Card>
        <Card title={s.cardWarn} headingLevel={3} tone="warn">
          <p>{s.cardText}</p>
        </Card>
        <Part name="Figure">
          <Specimen label={s.play}>
            <Button onClick={() => setCount(count + 1)}>{s.one}</Button>
          </Specimen>
          <Specimen label={s.play}>
            <Button onClick={() => setCount(count - 1)}>{s.less}</Button>
          </Specimen>
          <Specimen label={s.rest}>
            <strong><Figure value={count}>{count}</Figure></strong>
          </Specimen>
        </Part>
        <Part name="Comb">
          <Specimen wide label={s.rest}>
            <div className="gallery-comb"><Comb /></div>
          </Specimen>
        </Part>
        <Part name="BrandLogo, Kibi">
          <Specimen label="BrandLogo">
            <BrandLogo />
          </Specimen>
          <Specimen label="idle">
            <Kibi mood="idle" />
          </Specimen>
          <Specimen label="success">
            <Kibi mood="success" />
          </Specimen>
        </Part>
      </Group>
    </>
  );
}

/** One place of ui/Segmented in a state a pointer or a keyboard brings about; its label is what is hovered. */
const SegmentSpecimen = ({ chosen, show, disabled, name, words }: { chosen: boolean; show?: string; disabled?: boolean; name: string; words: [string, string] }) => (
  <fieldset className="segmented gallery-segmented">
    <legend className="visually-hidden">{name}</legend>
    <div className="segments">
      {words.map((word, i) => (
        <label key={word} data-show={i === 0 && show === "hover" ? show : undefined}>
          <Input type="radio" className="visually-hidden" name={name} checked={(i === 0) === chosen} disabled={disabled} onChange={nothing}
            data-show={i === 0 && show === "focus-visible" ? show : undefined} />
          {word}
        </label>
      ))}
    </div>
  </fieldset>
);

type SpecimenProps = { checked: boolean; children: ReactNode; disabled?: boolean; busy?: boolean; hint?: string; error?: string; note?: string; "data-show"?: string };

/** A checkbox, or a radio as the option of a group of one (KIN-434), checked or not. */
function ChoiceSpecimen({ kind, checked, ...p }: SpecimenProps & { kind: "Checkbox" | "Radio" }) {
  return kind === "Radio" ? (
    <RadioGroup legend={kind} hideLegend value={checked ? "x" : undefined} onValueChange={nothing}>
      <Radio value="x" {...p} />
    </RadioGroup>
  ) : (
    <Checkbox checked={checked} onCheckedChange={nothing} {...p} />
  );
}
