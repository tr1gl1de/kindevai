import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { TextField } from "../ui/Field";
import { Icon, type IconNode } from "../ui/Icon";
import * as lucide from "../ui/icons";
import * as own from "../ui/ownIcons";
import { CATALOG, THEMES, type Theme } from "./iconCatalog";
import { Group } from "./parts";
import type { Strings } from "./strings";

const ALL: Record<string, IconNode> = { ...lucide, ...own };

const Example = ({ good, label, title, children }: { good: boolean; label: string; title: string; children: ReactNode }) => (
  <figure className="gallery-example" data-good={good}>
    <figcaption>
      <Icon of={good ? lucide.successIcon : lucide.errorIcon} size={16} /> <strong>{label}</strong> {title}
    </figcaption>
    <div className="stack">{children}</div>
  </figure>
);

const Line = ({ icon, tone, children }: { icon?: IconNode; tone?: string; children: ReactNode }) => (
  <span className="line" data-tone={tone}>
    {icon && <Icon of={icon} />}
    <span>{children}</span>
  </span>
);

function Examples({ s }: { s: Strings }) {
  return (
    <div className="gallery-examples">
      <Example good label={s.yes} title={s.yesWord}><Line icon={lucide.repositoriesIcon}>{s.projects}</Line></Example>
      <Example good={false} label={s.no} title={s.noWord}><Icon of={lucide.repositoriesIcon} /></Example>
      <Example good label={s.yes} title={s.yesState}>
        <Line icon={own.agentDoneIcon} tone="success">{s.ready}</Line>
        <Line icon={own.agentFailedIcon} tone="danger">{s.failed}</Line>
      </Example>
      <Example good={false} label={s.no} title={s.noState}>
        <span className="gallery-dots" aria-hidden="true"><i data-tone="success" /><i data-tone="danger" /></span>
      </Example>
      <Example good label={s.yes} title={s.yesKind}>
        <Line icon={lucide.decisionsIcon}>{s.merge}</Line>
        <Line icon={lucide.blockedIcon}>{s.build}</Line>
      </Example>
      <Example good={false} label={s.no} title={s.noKind}>
        <Line icon={lucide.tasksIcon}>{s.merge}</Line>
        <Line icon={lucide.tasksIcon}>{s.build}</Line>
      </Example>
      <Example good label={s.yes} title={s.yesMark}><Line icon={lucide.integrationsIcon}>GitHub</Line></Example>
      <Example good={false} label={s.no} title={s.noMark}><span className="gallery-mark">?</span></Example>
    </div>
  );
}

/** Every icon by theme (KIN-374): its meaning in both languages, its name in code and its three sizes. */
export function Icons({ s }: { s: Strings }) {
  const { i18n } = useTranslation();
  const ru = i18n.resolvedLanguage === "ru";
  const [query, setQuery] = useState("");
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const shown = (Object.keys(CATALOG) as Theme[])
    .map((theme) => ({ theme, rows: CATALOG[theme].filter((row) => words.every((w) => row.join(" ").toLowerCase().includes(w))) }))
    .filter(({ rows }) => rows.length > 0);
  return (
    <>
      <TextField label={s.iconFind} value={query} onChange={(e) => setQuery(e.target.value)} />
      <output className="muted">{shown.length ? `${s.iconCount}: ${shown.reduce((n, x) => n + x.rows.length, 0)}` : s.iconNone}</output>
      <div className="gallery-icons">
        {shown.map(({ theme, rows }) => (
          <section key={theme}>
            <h2>{THEMES[theme][ru ? "ru" : "en"]}</h2>
            <ul className="plain-list gallery-icon-list">
              {rows.map(([name, en, ruName]) => (
                <li key={name}>
                  <span className="gallery-icon-sizes">
                    {([24, 20, 16] as const).map((size) => <Icon key={size} of={ALL[name]!} size={size} />)}
                  </span>
                  <strong>{ru ? ruName : en}</strong>
                  <span className="muted small" lang={ru ? "en" : "ru"}>{ru ? en : ruName}</span>
                  <code>{name}</code>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
      <Group title={`${s.yes} / ${s.no}`}>
        <Examples s={s} />
      </Group>
    </>
  );
}
