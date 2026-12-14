import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Avatar } from "../ui/Avatar";
import { Badge, LevelBadge } from "../ui/Badge";
import { BrandLogo } from "../ui/BrandLogo";
import { BareButton, Button, IconButton, type ButtonVariant } from "../ui/Button";
import { Card } from "../ui/Card";
import { Checkbox, Radio, Switch } from "../ui/Choice";
import { CliText, Name } from "../ui/CliText";
import { ExternalLink } from "../ui/ExternalLink";
import { Icon, type IconName } from "../ui/Icon";
import { Input, Select, TextArea } from "../ui/Input";
import { Kibi } from "../ui/Kibi";
import { Progress } from "../ui/Progress";
import { RelativeTime } from "../ui/RelativeTime";
import { Segmented } from "../ui/Segmented";
import { Skeleton } from "../ui/Skeleton";
import { Spinner } from "../ui/Spinner";
import { Tag } from "../ui/Tag";
import { strings } from "./strings";
import { showTheme, THEMES, type GalleryTheme } from "./theme";
import "./gallery.css";

const ICONS: readonly IconName[] = ["chevronDown", "chevronRight", "chevronUp", "panel", "signOut", "search", "filter"];
const VARIANTS: readonly ButtonVariant[] = ["primary", "secondary", "ghost", "danger"];
const SHOWN = [["rest", undefined], ["hover", "hover"], ["focus", "focus-visible"], ["active", "active"]] as const;
const nothing = () => {};

const Refresh = () => (
  <Icon>
    <path d="M20 6v5h-5M4 18v-5h5M6.5 9a6.5 6.5 0 0 1 11-2.5L20 11M4 13l2.5 4.500a6.5 6.5 0 0 0 11-2.500" />
  </Icon>
);

/** One atom: its name in the code and its states. */
const Atom = ({ name, children }: { name: string; children: ReactNode }) => (
  <Card title={name} headingLevel={3}>
    <div className="gallery-specimens">{children}</div>
  </Card>
);

const Specimen = ({ label, wide, children }: { label: string; wide?: boolean; children: ReactNode }) => (
  <figure className={wide ? "gallery-specimen gallery-wide" : "gallery-specimen"}>
    {children}
    <figcaption>{label}</figcaption>
  </figure>
);

const Group = ({ title, children }: { title: string; children: ReactNode }) => (
  <section className="gallery-group">
    <h2>{title}</h2>
    <div className="gallery-atoms">{children}</div>
  </section>
);

/** Every atom of web/src/ui in every state (KIN-333): the owner's and the developer's view of the set. */
export function Gallery() {
  const { i18n } = useTranslation();
  const lang = i18n.resolvedLanguage === "ru" ? "ru" : "en";
  const s = strings[lang];
  const [theme, setTheme] = useState<GalleryTheme>("system");
  const [on, setOn] = useState(true);
  const [done, setDone] = useState(false);
  const [recent] = useState(() => new Date(Date.now() - 3 * 60_000).toISOString());
  return (
    <main className="gallery">
      <h1>{s.title}</h1>
      <p className="gallery-intro">{s.intro}</p>
      <div className="gallery-bar">
        <Segmented label={s.theme} value={theme} options={THEMES.map((x) => ({ value: x, label: s.themes[x] }))}
          onChange={(x) => {
            showTheme(x);
            setTheme(x);
          }} />
        <Segmented label={s.language} value={lang} options={[{ value: "en", label: "English" }, { value: "ru", label: "Русский" }]} onChange={(x) => void i18n.changeLanguage(x)} />
      </div>
      <div className="gallery-groups">
        <Group title={s.groups.actions}>
          {VARIANTS.map((v) => (
            <Atom key={v} name={`Button ${v}`}>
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
            </Atom>
          ))}
          <Atom name="Button icon, done">
            <Specimen label={s.icon}>
              <Button icon={<Refresh />}>{s.refresh}</Button>
            </Specimen>
            <Specimen label={s.done}>
              <Button icon={<Refresh />} done>{s.refresh}</Button>
            </Specimen>
            <Specimen label={s.play}>
              <Button icon={<Refresh />} done={done} onClick={() => setDone(!done)}>{s.copy}</Button>
            </Specimen>
          </Atom>
          <Atom name="IconButton">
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
          </Atom>
          <Atom name="BareButton">
            {SHOWN.map(([label, show]) => (
              <Specimen key={label} label={s[label]}>
                <BareButton className="user-menu-button" data-show={show}>{s.agent}</BareButton>
              </Specimen>
            ))}
          </Atom>
          <Atom name="a, ExternalLink">
            <Specimen label={s.rest}>
              <a className="tap-link" href="#link">{s.link}</a>
            </Specimen>
            <Specimen label={s.focus}>
              <a className="tap-link" href="#link" data-show="focus-visible">{s.link}</a>
            </Specimen>
            <Specimen label="ExternalLink">
              <ExternalLink className="tap-link" href="https://example.com/">{s.external}</ExternalLink>
            </Specimen>
          </Atom>
        </Group>

        <Group title={s.groups.choice}>
          {([["Checkbox", Checkbox], ["Radio", Radio]] as const).map(([name, Control]) => (
            <Atom key={name} name={name}>
              <Specimen label={s.off}>
                <Control checked={false} onChange={nothing}>{s.option}</Control>
              </Specimen>
              <Specimen label={s.on}>
                <Control checked onChange={nothing}>{s.option}</Control>
              </Specimen>
              <Specimen label={s.focus}>
                <Control checked onChange={nothing} data-show="focus-visible">{s.option}</Control>
              </Specimen>
              <Specimen label={s.disabled}>
                <Control checked disabled>{s.option}</Control>
              </Specimen>
              <Specimen label={s.busy}>
                <Control checked busy>{s.option}</Control>
              </Specimen>
              <Specimen label={s.hint}>
                <Control checked onChange={nothing} hint={s.optionHint}>{s.option}</Control>
              </Specimen>
              <Specimen label={s.invalid}>
                <Control checked={false} onChange={nothing} error={s.optionError}>{s.option}</Control>
              </Specimen>
              <Specimen label={s.note}>
                <Control checked onChange={nothing} note={s.optionHint}>{s.option}</Control>
              </Specimen>
            </Atom>
          ))}
          <Atom name="Switch">
            <Specimen label={s.play}>
              <Switch checked={on} onChange={(e) => setOn(e.target.checked)}>{s.mute}</Switch>
            </Specimen>
            <Specimen label={s.off}>
              <Switch checked={false} onChange={nothing}>{s.mute}</Switch>
            </Specimen>
            <Specimen label={s.focus}>
              <Switch checked onChange={nothing} data-show="focus-visible">{s.mute}</Switch>
            </Specimen>
            <Specimen label={s.disabled}>
              <Switch checked disabled>{s.mute}</Switch>
            </Specimen>
            <Specimen label={s.busy}>
              <Switch checked busy>{s.mute}</Switch>
            </Specimen>
            <Specimen label={s.hint}>
              <Switch checked onChange={nothing} hint={s.optionHint}>{s.mute}</Switch>
            </Specimen>
          </Atom>
        </Group>

        <Group title={s.groups.input}>
          <Atom name="Input">
            <Specimen wide label={s.empty}>
              <Input aria-label={s.name} placeholder={s.placeholder} />
            </Specimen>
            <Specimen wide label={s.filled}>
              <Input aria-label={s.name} defaultValue={s.value} />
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
          </Atom>
          <Atom name="Select">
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
          </Atom>
          <Atom name="TextArea">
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
          </Atom>
        </Group>

        <Group title={s.groups.state}>
          <Atom name="Badge">
            {(["neutral", "info", "success", "warning", "danger"] as const).map((tone) => (
              <Specimen key={tone} label={tone}>
                <Badge tone={tone}>{s.states[tone]}</Badge>
              </Specimen>
            ))}
            <Specimen label="accent">
              <Badge accent>{s.agent}</Badge>
            </Specimen>
          </Atom>
          <Atom name="Tag">
            <Specimen label={s.rest}>
              <Tag color="#2563eb">{s.value}</Tag>
            </Specimen>
            <Specimen label={s.empty}>
              <Tag>{s.value}</Tag>
            </Specimen>
          </Atom>
          <Atom name="LevelBadge">
            {(["info", "ok", "warning", "high", "critical"] as const).map((level) => (
              <Specimen key={level} label={level}>
                <LevelBadge level={level}>{s.levels[level]}</LevelBadge>
              </Specimen>
            ))}
          </Atom>
          <Atom name="Avatar">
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
          </Atom>
        </Group>

        <Group title={s.groups.progress}>
          <Atom name="Progress">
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
          </Atom>
          <Atom name="Spinner, Skeleton">
            <Specimen label={s.small}>
              <Spinner size="sm" />
            </Specimen>
            <Specimen label={s.rest}>
              <Spinner />
            </Specimen>
            <Specimen wide label={s.loading}>
              <Skeleton lines={3} />
            </Specimen>
          </Atom>
        </Group>

        <Group title={s.groups.content}>
          <Atom name="h3, p, .muted">
            <Specimen wide label={s.rest}>
              <div>
                <h4>{s.heading}</h4>
                <p>{s.body}</p>
                <p className="muted">{s.muted}</p>
                <hr />
              </div>
            </Specimen>
          </Atom>
          <Atom name="kbd, code, CliText, Name">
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
          </Atom>
          <Atom name="Icon, RelativeTime">
            {ICONS.map((name) => (
              <Specimen key={name} label={name}>
                <Icon name={name} />
              </Specimen>
            ))}
            <Specimen label={s.time}>
              <RelativeTime iso={recent} />
            </Specimen>
          </Atom>
        </Group>

        <Group title={`${s.groups.surface}, ${s.groups.brand.toLowerCase()}`}>
          <Card title={s.card} headingLevel={3} actions={<Button size="sm">{s.refresh}</Button>} footer={<Button>{s.save}</Button>}>
            <p>{s.cardText}</p>
          </Card>
          <Card title={s.cardWarn} headingLevel={3} tone="warn">
            <p>{s.cardText}</p>
          </Card>
          <Atom name="BrandLogo, Kibi">
            <Specimen label="BrandLogo">
              <BrandLogo />
            </Specimen>
            <Specimen label="idle">
              <Kibi mood="idle" />
            </Specimen>
            <Specimen label="success">
              <Kibi mood="success" />
            </Specimen>
          </Atom>
        </Group>
      </div>
    </main>
  );
}
