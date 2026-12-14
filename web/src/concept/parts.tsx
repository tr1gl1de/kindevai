// KIN-373: the parts both variants are made of. They differ in where these stand, not in what they say.
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { Badge, ToneIcon, type Tone } from "../ui/Badge";
import { Button, buttonClass } from "../ui/Button";
import { Checkbox } from "../ui/Choice";
import { Dialog } from "../ui/Dialog";
import { SelectField, TextAreaField, TextField } from "../ui/Field";
import { FilePicker } from "../ui/FilePicker";
import { Icon } from "../ui/Icon";
import { addIcon, agentIcon, closedIcon, doneIcon, openIcon } from "../ui/icons";
import { Spinner } from "../ui/Spinner";
import { ago, groupOf, PROBLEMS, PROJECTS, saying, STUCK, TASKS, WORKING, type Task } from "./model";
import { PLACES } from "./places";
import { changesOf, LOG, talkOf, TODO, type FileChange } from "./samples";
import { useConcept } from "./state";

export const plural = (n: number, one: string, few: string, many: string) => {
  const d = n % 10;
  const h = n % 100;
  return `${n} ${d === 1 && h !== 11 ? one : d >= 2 && d <= 4 && (h < 12 || h > 14) ? few : many}`;
};
const files = (n: number) => plural(n, "файл", "файла", "файлов");

export function toneOf(t: Task): Tone {
  if (t.state === "FAILED" || t.blocker?.kind === "merge_failed") return "danger";
  if (groupOf(t) === "you") return "warning";
  if (groupOf(t) === "working") return "info";
  return t.state === "COMPLETED" ? "success" : "neutral";
}

/** One task in a list: its name, what it is doing in words, how long. */
export function TaskRow({ task, current, short, to }: { task: Task; current?: boolean; short?: boolean; to?: string }) {
  const { decided } = useConcept();
  const tone = decided[task.id] ? "success" : toneOf(task);
  return (
    <Link to={to ?? `/tasks/${task.id}`} className="ide-row" aria-current={current ? "page" : undefined}>
      {tone === "neutral" ? <span className="ide-dot" aria-hidden="true" /> : tone === "info" ? <Icon of={agentIcon} size={16} tone="info" className="ide-tone" /> : <ToneIcon tone={tone} className="ide-tone" size={16} />}
      <span className="ide-row-text">
        <span className="ide-row-title">{task.title}</span>
        <span className={short ? "visually-hidden" : "ide-row-about"}>{decided[task.id] ? "Решение принято" : saying(task)}</span>
      </span>
      <span className="ide-row-side">{ago(task.updatedAt)}</span>
    </Link>
  );
}

const SIGN = { " ": " ", "+": "+", "-": "−", "@": "", "<": "‹", ">": "›" } as const;
const SAID = { " ": "", "+": "добавлено: ", "-": "удалено: ", "@": "", "<": "в задаче: ", ">": "в dev: " } as const;
const KIND = { " ": "same", "+": "add", "-": "del", "@": "place", "<": "ours", ">": "theirs" } as const;

/** The text of one file's changes: the sign, the colour and a word for screen readers say the same. */
export function Diff({ file }: { file: FileChange }) {
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- what scrolls must be reachable by keyboard (WCAG 2.1.1)
    <section className="ide-diff" aria-label={`Изменения в ${file.path}`} tabIndex={0}>
      <ol className="plain-list">
        {file.lines.map(([kind, text], i) => (
          <li key={i} className="ide-line" data-kind={KIND[kind]}>
            <span className="ide-sign" aria-hidden="true">{SIGN[kind]}</span>
            <span className="visually-hidden">{SAID[kind]}</span>
            <code>{text || " "}</code>
          </li>
        ))}
      </ol>
    </section>
  );
}

/** The changes of a task, file by file. "Просмотрено" is the person's own mark: it folds the file and counts. */
export function Changes({ task, marks = true }: { task: Task; marks?: boolean }) {
  const { viewed, toggleViewed, say } = useConcept();
  const changes = changesOf(task.title);
  const [asked, setAsked] = useState<string | null>(null);
  const [text, setText] = useState("");
  if (changes.length === 0) return <p className="muted">Изменений пока нет: агент ещё не писал код.</p>;
  const seen = changes.filter((f) => viewed.includes(`${task.id}:${f.path}`)).length;
  return (
    <div className="ide-changes">
      <p className="ide-changes-sum">
        {files(changes.length)}, <span className="ide-add">+{changes.reduce((n, f) => n + f.added, 0)}</span> <span className="ide-del">−{changes.reduce((n, f) => n + f.removed, 0)}</span>
        {marks && <span className="muted"> · просмотрено {seen} из {changes.length}</span>}
      </p>
      {changes.map((f) => {
        const key = `${task.id}:${f.path}`;
        const done = marks && viewed.includes(key);
        return (
          <section key={f.path} className="ide-file" aria-label={f.path}>
            <div className="ide-file-head">
              <Icon of={done ? closedIcon : openIcon} size={16} />
              <h3 className="ide-file-name">{f.path}</h3>
              {f.isNew && <Badge>новый</Badge>}
              <span className="ide-file-count"><span className="ide-add">+{f.added}</span> <span className="ide-del">−{f.removed}</span></span>
              {marks && <Checkbox checked={done} onChange={() => toggleViewed(key)}>Просмотрено</Checkbox>}
            </div>
            {!done && (
              <>
                <Diff file={f} />
                {marks && (asked === f.path ? (
                  <form className="ide-ask" onSubmit={(e) => {
                    e.preventDefault();
                    if (text.trim()) say(task.id, `${f.path}: ${text}`);
                    setAsked(null);
                    setText("");
                  }}>
                    <TextAreaField label="Что не так в этом файле?" rows={2} measure="full" value={text} onChange={(e) => setText(e.target.value)} />
                    <div className="actions">
                      <Button type="submit" size="sm">Отправить агенту</Button>
                      <Button variant="ghost" size="sm" onClick={() => setAsked(null)}>Не нужно</Button>
                    </div>
                  </form>
                ) : (
                  <div className="ide-ask"><Button variant="ghost" size="sm" onClick={() => setAsked(f.path)}>Написать замечание к файлу</Button></div>
                ))}
              </>
            )}
          </section>
        );
      })}
    </div>
  );
}

/** Steps of the plan as a list to follow: what is done, what goes on, what comes. */
export function Todo() {
  return (
    <ol className="plain-list ide-todo" aria-label="Что уже сделано и что осталось">
      {TODO.map((x) => (
        <li key={x.text} data-state={x.state}>
          {x.state === "done" ? <Icon of={doneIcon} size={16} /> : x.state === "now" ? <Spinner size="sm" /> : <span className="ide-dot" aria-hidden="true" />}
          <span>{x.text}<span className="visually-hidden">{x.state === "done" ? ": готово" : x.state === "now" ? ": сейчас" : ": ещё не начато"}</span></span>
        </li>
      ))}
    </ol>
  );
}

export function PlanView({ task }: { task: Task }) {
  return (
    <div className="stack ide-prose">
      {task.summary && <p>{task.summary}</p>}
      <ol className="plain-list ide-plan">
        {task.steps.map((s, i) => (
          <li key={s.key}>
            <h3 className="heading-text">{i + 1}. {s.title}</h3>
            <p className="muted small">{s.repository}, только <code>{s.scope.join(", ")}</code></p>
            <p className="small">{s.state === "SUCCEEDED" ? `Готово: ${files(s.files.length)}, тесты прошли` : s.state === "RUNNING" ? `Идёт на ${s.machine}` : "Ещё не начат"}</p>
          </li>
        ))}
      </ol>
      {task.steps.length === 0 && <p className="muted">Плана пока нет.</p>}
    </div>
  );
}

export function Checks({ task }: { task: Task }) {
  const rows: { tone: Tone; what: string; about: string }[] = [
    ...task.steps.filter((s) => s.tests).map((s) => ({ tone: "success" as const, what: "Тесты агента прошли", about: `${s.tests} в ${s.repository}` })),
    ...task.steps.filter((s) => s.state === "SUCCEEDED").map((s) => ({ tone: "success" as const, what: "Codex проверил код", about: `Замечаний нет: ${s.title}` })),
    ...task.prs.map((p) => ({ tone: p.merge === "failed" ? ("danger" as const) : p.ci === "passed" ? ("success" as const) : ("info" as const), what: p.merge === "failed" ? `PR #${p.number}: GitHub не слил` : p.ci === "passed" ? `PR #${p.number}: CI зелёный` : `PR #${p.number}: CI ещё не ответил`, about: p.repository })),
  ];
  if (rows.length === 0) return <p className="muted">Проверять пока нечего.</p>;
  return (
    <ul className="plain-list ide-checks">
      {rows.map((r, i) => (
        <li key={i} className="line">
          {r.tone !== "neutral" && <ToneIcon tone={r.tone} className="ide-tone" size={16} />}
          <span>{r.what} <span className="muted">· {r.about}</span></span>
        </li>
      ))}
    </ul>
  );
}

/** A second press of a double click decides nothing: the buttons listen 600 ms after they appear (KIN-277). */
function useArmed(key: string) {
  const [armed, setArmed] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setArmed(key), 600);
    return () => clearTimeout(timer);
  }, [key]);
  return armed === key;
}

const RISK: Record<string, string> = { migrations: "меняет миграции базы", security: "меняет вход в приложение", paths: "меняет файлы выкладки" };

/**
 * The decision. What is being agreed to stands before the buttons and is never cut: the risk and its reason, the files or places,
 * the checks, what happens next, the plan's revision.
 */
export function Decision({ task, children }: { task: Task; children?: ReactNode }) {
  const { decided, decide } = useConcept();
  const armed = useArmed(task.id);
  const [back, setBack] = useState(false);
  const [why, setWhy] = useState("");
  const [error, setError] = useState(false);
  const id = useId();
  const merge = task.blocker?.kind === "approval_merge";
  if (!task.blocker?.kind.startsWith("approval")) return null;
  if (decided[task.id])
    return (
      <output className="ide-decision">
        <p className="line"><ToneIcon tone="success" className="ide-tone" size={16} /> {decided[task.id] === "back" ? "Замечания у агента, он вернётся с новой версией." : merge ? "Одобрено. Сливаем в dev." : "Одобрено. Агент начинает работу."}</p>
      </output>
    );
  const reason = task.approvals.flatMap((a) => a.findings).map((f) => RISK[f.category])[0] ?? "так его оценил планировщик";
  const changes = changesOf(task.title);
  return (
    <section className="ide-decision" aria-labelledby={id}>
      <div className="ide-decision-text">
        <h2 id={id}>{merge ? "Сливаем в dev?" : "Начинаем по этому плану?"}</h2>
        <p className="small">
          <strong>Риск {task.risk}</strong>: {reason}. {merge ? `${files(changes.length || 2)}, CI зелёный, Codex замечаний не нашёл.` : <>Агент сможет менять только <code>{task.steps.flatMap((s) => s.scope).join(", ")}</code>.</>}{" "}
          <span className="muted">{merge ? "В main ничего не попадёт." : "В dev без вас ничего не попадёт."} План, версия {task.revision}.</span>
        </p>
        {children}
      </div>
      {back ? (
        <form className="ide-back" onSubmit={(e) => {
          e.preventDefault();
          if (why.trim()) decide(task.id, "back");
          else setError(true);
        }}>
          <TextAreaField label="Что поправить?" rows={2} measure="full" value={why} error={error && !why.trim() ? "Напишите, что поправить: без этого агент не поймёт, что не так" : undefined} onChange={(e) => setWhy(e.target.value)} />
          <div className="actions">
            <Button type="submit" size="sm">Вернуть агенту</Button>
            <Button variant="ghost" size="sm" onClick={() => setBack(false)}>Передумал</Button>
          </div>
        </form>
      ) : (
        <div className="actions">
          <Button onClick={() => armed && setBack(true)}>Вернуть с замечаниями</Button>
          <Button variant="primary" onClick={() => armed && decide(task.id, "yes")}>{merge ? "Слить в dev" : "Начать работу"}</Button>
        </div>
      )}
    </section>
  );
}

/** Why a task stands still: the cause, who acts and the one thing that helps. */
export function Cause({ task }: { task: Task }) {
  const { say, said } = useConcept();
  if (task.id !== STUCK.id) return task.blocker && !task.blocker.kind.startsWith("approval") ? <p className="ide-cause">{saying(task)}.</p> : null;
  const sent = (said[task.id] ?? []).length > 0;
  return (
    <section className="ide-cause" aria-label="Почему стоит">
      <div className="ide-decision-text">
        <h2>Задачу и dev меняли в одном месте</h2>
        <p className="small">
          Пока агент работал, в dev поправили тот же файл, <code>internal/payouts/fx.go</code>. Повторить слияние не поможет: сначала нужно выбрать, какой курс брать.
        </p>
      </div>
      {sent ? <output className="line"><ToneIcon tone="success" className="ide-tone" size={16} /> Агент взялся за конфликт.</output> : (
        <div className="actions">
          <Button onClick={() => say(task.id, "Оставь правило из dev: последний курс, устаревший не принимать.")}>Оставить как в dev</Button>
          <Button variant="primary" onClick={() => say(task.id, "Объедини: курс на день расчёта, устаревший не принимать.")}>Объединить оба правила</Button>
        </div>
      )}
    </section>
  );
}

/** The conversation: people, the agent, what it did, what it thinks now (folded, KIN-371), and the line for the next word. */
export function Talk({ task }: { task: Task }) {
  const { said, say } = useConcept();
  const [text, setText] = useState("");
  const lines = [...talkOf(task.title), ...(said[task.id] ?? [])];
  const working = task.id === WORKING.id;
  return (
    <div className="ide-talk">
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- what scrolls must be reachable by keyboard (WCAG 2.1.1) */}
      <section className="ide-talk-lines" aria-label="Разговор" tabIndex={0}>
        {working && <Todo />}
        {lines.length === 0 && <p className="muted">Спросите агента о задаче или уточните, что нужно.</p>}
        {lines.map((x, i) =>
          x.who === "new" ? <p key={i} className="ide-new"><span>{x.text}</span></p>
          : x.who === "did" ? <p key={i} className="ide-did"><Icon of={doneIcon} size={14} /><span>{x.text}{x.detail && <span className="muted"> · {x.detail}</span>}</span></p>
          : x.who === "thinks" ? <details key={i} className="ide-thinks"><summary>Ход мыслей</summary><p>{x.text}</p></details>
          : <div key={i} className="ide-said" data-who={x.who}><p className="ide-who">{x.who === "you" ? "Вы" : "Claude Code"}</p><p>{x.text}</p></div>,
        )}
        {working && <output className="line small"><Spinner size="sm" /> Проверяет тестами, 40 с</output>}
      </section>
      <form className="ide-say" onSubmit={(e) => {
        e.preventDefault();
        if (text.trim()) say(task.id, text.trim());
        setText("");
      }}>
        <TextAreaField label="Сообщение агенту" rows={2} measure="full" placeholder="Например: добавь тест на отказ банка" value={text} onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) e.currentTarget.form?.requestSubmit();
          }} />
        <div className="ide-say-foot">
          <span className="muted tiny">{working ? "Агент прочтёт после текущего шага" : "Ctrl+Enter отправляет"}</span>
          <Button type="submit" size="sm">Отправить</Button>
        </div>
      </form>
    </div>
  );
}

export const LogView = () => (
  // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- what scrolls must be reachable by keyboard (WCAG 2.1.1)
  <pre className="ide-log" tabIndex={0} aria-label="Журнал попытки" lang="en">{LOG.join("\n")}</pre>
);

export function Problems() {
  return (
    <ul className="plain-list">
      {PROBLEMS.map((p) => (
        <li key={p.id}>
          <Link to={p.to} className="ide-row">
            <ToneIcon tone={p.tone} className="ide-tone" size={16} />
            <span className="ide-row-text"><span className="ide-row-title">{p.what}</span><span className="ide-row-about">{p.why}</span></span>
            <span className="ide-row-side">{p.where}</span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

/** A new task: the title, the text, files, the repository (KIN-369's form takes this place). Creating it starts nothing. */
export function NewTask({ onDone }: { onDone: () => void }) {
  const { draft, setDraft } = useConcept();
  const [title, setTitle] = useState("");
  const first = useRef<HTMLInputElement>(null);
  useEffect(() => first.current?.focus(), []);
  const [picked, setPicked] = useState<string[]>([]);
  const [error, setError] = useState(false);
  const [created, setCreated] = useState(false);
  if (created)
    return (
      <div className="stack ide-prose">
        <output>Задача создана</output>
        <p>Агент прочитает репозиторий и предложит план. Код он начнёт менять только после вашего «да».</p>
        <div className="actions"><Button variant="primary" onClick={onDone}>Составить план</Button></div>
      </div>
    );
  return (
    <form className="stack ide-prose" onSubmit={(e) => {
      e.preventDefault();
      if (title.trim()) setCreated(true);
      else setError(true);
    }}>
      <TextField label="Название" measure="full" ref={first} value={title} error={error && !title.trim() ? "Назовите задачу, хватит нескольких слов" : undefined} onChange={(e) => setTitle(e.target.value)} />
      <TextAreaField label="Что нужно сделать" rows={7} measure="full" value={draft} onChange={(e) => setDraft(e.target.value)} hint="Зачем это нужно, как понять, что получилось, чего не трогать" />
      <FilePicker label="Добавить файлы" hint="Или перетащите сюда. До 20 МБ каждый" onFiles={(list) => setPicked(list.map((f) => f.name))}>
        {picked.length > 0 && <p className="small">{picked.join(", ")}</p>}
      </FilePicker>
      <div className="ide-two">
        <SelectField label="Проект" measure="full">{PROJECTS.map((p) => <option key={p}>{p}</option>)}</SelectField>
        <SelectField label="С какого репозитория начать" measure="full"><option>payments-api</option><option>checkout-web</option></SelectField>
      </div>
      <div className="actions"><Button type="submit" variant="primary">Создать задачу</Button></div>
      <p className="muted small">После создания ничего не запустится. Сначала агент предложит план.</p>
    </form>
  );
}

/** Search everywhere: tasks and places in one list; Enter opens the first. Links only, as today's palette. */
export function SearchEverywhere({ onClose }: { onClose: () => void }) {
  const [q, setQ] = useState("");
  const navigate = useNavigate();
  const has = (s: string) => q.toLowerCase().split(/\s+/).every((w) => s.toLowerCase().includes(w));
  const tasks = TASKS.filter((t) => has(`${t.key} ${t.title} ${t.project}`)).slice(0, 6);
  const places = PLACES.filter((p) => !p.name.startsWith("Старый") && has(`${p.name} ${p.holds}`)).slice(0, 5);
  const found = [...tasks.map((t) => ({ to: `/tasks/${t.id}`, name: t.title, about: t.key || t.project })), ...places.map((p) => ({ to: `/${p.address}`, name: p.name, about: p.holds }))];
  return (
    <Dialog title="Найти и открыть" onClose={onClose} initialFocus="control">
      <form onSubmit={(e) => {
        e.preventDefault();
        if (found[0]) void navigate(found[0].to);
        onClose();
      }}>
        <TextField label="Задача, проект, раздел" type="search" measure="full" value={q} onChange={(e) => setQ(e.target.value)} />
      </form>
      <ul className="plain-list">
        {found.map((f) => (
          <li key={f.to}><Link to={f.to} className="ide-row" onClick={onClose}><span className="ide-row-text"><span className="ide-row-title">{f.name}</span><span className="ide-row-about">{f.about}</span></span></Link></li>
        ))}
      </ul>
      {found.length === 0 && <p className="muted">Ничего не нашлось.</p>}
    </Dialog>
  );
}

/** A screen of today's app that the prototype does not draw: what it holds and where it goes. */
export function PlacePage({ pathname, variant }: { pathname: string; variant: "a" | "b" }) {
  const place = PLACES.find((p) => p.address === (pathname.split("/")[1] ?? ""));
  return (
    <div className="stack ide-prose">
      <h1 className="page-heading" tabIndex={-1}>{place?.name ?? "Такой страницы нет"}</h1>
      {place && (
        <>
          <p>Здесь всё, что есть сегодня: {place.holds}.</p>
          <p className="muted">Место в новом каркасе: {variant === "a" ? place.a : place.b}. В прототипе этот экран не нарисован.</p>
        </>
      )}
      <p><Link to="/" className={buttonClass()}>К началу</Link></p>
    </div>
  );
}

/** Which task an address opens; an approval's address opens its task. */
export function useTaskAt(pathname: string): Task | undefined {
  const [, kind, id] = pathname.split("/");
  if (kind === "approvals") return TASKS.find((t) => t.approvals.some((a) => a.id === id));
  return kind === "tasks" ? TASKS.find((t) => t.id === id) : undefined;
}
export const useNewTask = () => useSearchParams()[0].get("new") === "1";

export const NewTaskLink = ({ small }: { small?: boolean }) => (
  <Link to="/tasks?new=1" className={buttonClass("secondary", small ? "sm" : "md")}><Icon of={addIcon} size={16} /> Новая задача</Link>
);
