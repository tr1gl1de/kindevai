// KIN-373, variant A "Мастерская": the task is a workspace. Places on the left edge, the work in tabs in the middle, the agent beside
// it, what went wrong and the log at the bottom, the state of everything on the last line.
import { useEffect, useState, type ReactNode } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import { BrandLogo } from "../ui/BrandLogo";
import { BareButton, Button, IconButton } from "../ui/Button";
import { Icon, type IconNode } from "../ui/Icon";
import { agentIcon, boardIcon, inboxIcon, machinesIcon, moreIcon, overviewIcon, searchIcon, settingsIcon, sidePanelIcon, tasksIcon, errorIcon } from "../ui/icons";
import { Tabs } from "../ui/Tabs";
import { useMediaQuery } from "../ui/useMediaQuery";
import { ago, groupOf, GROUPS, PROBLEMS, PROJECTS, REVIEW, saying, STUCK, TASKS, tasksOf, WAITING, WORKING, type Task } from "./model";
import { Cause, Changes, Checks, Decision, LogView, NewTask, NewTaskLink, PlacePage, PlanView, plural, Problems, SearchEverywhere, Talk, TaskRow, useNewTask, useTaskAt } from "./parts";
import { Splitter } from "./Splitter";
import { useConcept, useKeys, useKept } from "./state";

const RAIL: { to: string; icon: IconNode; name: string }[] = [
  { to: "/", icon: overviewIcon, name: "Начало" },
  { to: "/inbox", icon: inboxIcon, name: "Ждут вас" },
  { to: "/tasks", icon: tasksIcon, name: "Задачи" },
  { to: "/board", icon: boardIcon, name: "Доска" },
  { to: "/machines", icon: machinesIcon, name: "Машины" },
  { to: "/agents", icon: agentIcon, name: "Агенты" },
];

const VIEWS = { plan: "План", changes: "Изменения", checks: "Проверки", details: "Сведения" } as const;
type View = keyof typeof VIEWS;

/** What a task opens on: the thing the person came for. Today's ?tab= addresses keep their meaning. */
function firstView(task: Task, asked: string | null, narrow: boolean): View | "talk" {
  if (asked && Object.hasOwn(VIEWS, asked)) return asked as View;
  if (asked === "steps") return "plan";
  if (narrow && (asked === "talk" || task.state === "RUNNING")) return "talk";
  if (task.blocker?.kind === "approval_plan" || task.steps.length === 0) return "plan";
  return task.blocker || task.state === "RUNNING" ? "changes" : "plan";
}

export function VariantA() {
  const { pathname } = useLocation();
  const { open, show } = useConcept();
  const task = useTaskAt(pathname);
  const creating = useNewTask();
  const wide = useMediaQuery("(min-width: 1024px)");
  const roomy = useMediaQuery("(min-width: 1280px)");
  const [left, setLeft] = useKept("left", 264);
  const [right, setRight] = useKept("right", 384);
  const [bottom, setBottom] = useKept("bottom", 200);
  const [explorer, setExplorer] = useKept("explorer", true);
  const [agent, setAgent] = useKept("agent", true);
  const [low, setLow] = useState<"problems" | "log" | null>(null);
  const [search, setSearch] = useState(false);
  const taskId = task?.id;
  useEffect(() => {
    if (taskId) show(taskId);
  }, [taskId, show]);
  const toggleLow = (what: "problems" | "log") => setLow(low === what ? null : what);
  // Alt+1 files, Alt+4 run, Alt+6 problems: where Rider has them.
  useKeys({
    "Alt+1": () => setExplorer(!explorer),
    "Alt+2": () => setAgent(!agent),
    "Alt+6": () => toggleLow("problems"),
    "Alt+4": () => toggleLow("log"),
    "Alt+0": () => {
      const any = explorer || agent || low !== null;
      setExplorer(!any);
      setAgent(!any);
      setLow(null);
    },
    search: () => setSearch(true),
  });
  const showExplorer = wide && roomy && explorer;
  const showAgent = wide && agent && task !== undefined && !creating;

  const page =
    creating ? <Pane title="Новая задача"><NewTask onDone={() => history.back()} /></Pane>
    : task ? <TaskWorkspace key={task.id} task={task} narrow={!wide} />
    : pathname === "/" ? <Start />
    : pathname === "/tasks" ? <Pane title="Задачи"><Explorer /></Pane>
    : pathname === "/inbox" ? <Pane title="Ждут вас"><ul className="plain-list">{tasksOf("you").map((t) => <li key={t.id}><TaskRow task={t} /></li>)}</ul><Problems /></Pane>
    : <div className="ide-page"><PlacePage pathname={pathname} variant="a" /></div>;

  return (
    <div className="ide ide-a">
      <header className="ide-top">
        <BrandLogo />
        {wide && task && <p className="ide-path"><span>{task.project}</span> <span aria-hidden="true">›</span> <span>{task.key || task.title}</span></p>}
        <Button size="sm" className="ide-find" icon={<Icon of={searchIcon} size={16} />} onClick={() => setSearch(true)}>
          Найти и открыть {wide && <kbd>Ctrl K</kbd>}
        </Button>
        {wide && (
          <div className="ide-toggles" role="toolbar" aria-label="Панели">
            <IconButton label="Проводник, Alt+1" size="sm" className="ide-flip" aria-pressed={showExplorer} icon={<Icon of={sidePanelIcon} size={16} />} onClick={() => setExplorer(!explorer)} />
            <IconButton label="Проблемы и журнал, Alt+6" size="sm" className="ide-turn" aria-pressed={low !== null} icon={<Icon of={sidePanelIcon} size={16} />} onClick={() => toggleLow("problems")} />
            <IconButton label="Агент, Alt+2" size="sm" aria-pressed={showAgent} icon={<Icon of={sidePanelIcon} size={16} />} onClick={() => setAgent(!agent)} />
          </div>
        )}
      </header>
      <nav className="ide-rail" aria-label="Разделы">
        {RAIL.filter((r) => wide || !["/machines", "/agents"].includes(r.to)).map((r) => (
          <Link key={r.to} to={r.to} className="ide-rail-link" aria-current={(task || creating ? r.to === "/tasks" : pathname === r.to) ? "page" : undefined}>
            <Icon of={r.icon} /> <span>{r.name}</span>
            {r.to === "/inbox" && <span className="ide-count">{WAITING}</span>}
          </Link>
        ))}
        <Link to="/settings" className="ide-rail-link ide-rail-last"><Icon of={wide ? settingsIcon : moreIcon} /> <span>{wide ? "Настройки" : "Ещё"}</span></Link>
      </nav>
      {showExplorer && (
        <aside id="ide-left" className="ide-left" style={{ width: left }} aria-label="Проводник">
          <div className="ide-panel-head"><h2>Проекты и задачи</h2></div>
          <div className="ide-panel-new"><NewTaskLink small /></div>
          <Explorer current={task?.id} short />
          <Splitter label="Ширина проводника" controls="ide-left" side="left" size={left} first={264} min={200} max={420} onSize={setLeft} onClose={() => setExplorer(false)} />
        </aside>
      )}
      <main id="main" className="ide-main" tabIndex={-1}>
        {wide && <OpenTabs open={open} current={task?.id} creating={creating} />}
        <div className="ide-work">{page}</div>
        {low && wide && (
          <section id="ide-low" className="ide-low" style={{ height: bottom }} aria-label="Проблемы и журнал">
            <Splitter label="Высота нижней панели" controls="ide-low" side="bottom" size={bottom} first={200} min={120} max={480} onSize={setBottom} onClose={() => setLow(null)} />
            <Tabs label="Нижняя панель" selected={low} onSelect={(id) => setLow(id as "problems" | "log")} tabs={[
              { id: "problems", label: `Проблемы ${PROBLEMS.length}`, content: <Problems /> },
              { id: "log", label: "Журнал", content: <LogView /> },
            ]} />
          </section>
        )}
      </main>
      {showAgent && (
        <aside id="ide-right" className="ide-right" style={{ width: right }} aria-label="Агент">
          <Splitter label="Ширина панели агента" controls="ide-right" side="right" size={right} first={384} min={300} max={640} onSize={setRight} onClose={() => setAgent(false)} />
          <div className="ide-panel-head"><h2>Агент</h2><span className="muted small">Claude Code{task.steps[0]?.machine && `, ${task.steps[0].machine}`}</span></div>
          <Talk key={task.id} task={task} />
        </aside>
      )}
      {wide && (
        <footer className="ide-status" aria-label="Состояние">
          <Link to={`/tasks/${WORKING.id}`}>Работают 2 агента</Link>
          <Link to="/inbox">{plural(WAITING, "дело ждёт", "дела ждут", "дел ждут")} вас</Link>
          <BareButton className="ide-status-button" aria-expanded={low === "problems"} onClick={() => toggleLow("problems")}><Icon of={errorIcon} size={14} /> {plural(PROBLEMS.length, "проблема", "проблемы", "проблем")}</BareButton>
          <span className="ide-status-right">
            {task && <BareButton className="ide-status-button" aria-expanded={low === "log"} onClick={() => toggleLow("log")}>Журнал</BareButton>}
            <span>Claude Code: осталось 4 % недельного лимита Opus</span>
          </span>
        </footer>
      )}
      {search && <SearchEverywhere onClose={() => setSearch(false)} />}
    </div>
  );
}

const Pane = ({ title, children }: { title: string; children: ReactNode }) => (
  <div className="ide-page stack"><h1 className="page-heading" tabIndex={-1}>{title}</h1>{children}</div>
);

/** Projects with their tasks: what needs the person first, finished work folded away. */
function Explorer({ current, short }: { current?: string; short?: boolean }) {
  return (
    <div className="ide-tree">
      {PROJECTS.map((p) => {
        const all = TASKS.filter((t) => t.project === p && groupOf(t) !== "done");
        const order = GROUPS.map((g) => g.id);
        return (
          <details key={p} open className="ide-project">
            <summary>{p} <span className="muted small">{all.length}</span></summary>
            <ul className="plain-list">
              {[...all].sort((a, b) => order.indexOf(groupOf(a)) - order.indexOf(groupOf(b))).map((t) => <li key={t.id}><TaskRow task={t} current={t.id === current} short={short} /></li>)}
            </ul>
          </details>
        );
      })}
    </div>
  );
}

/** The tasks somebody has open, like files in an editor: links, each with its own close button. */
function OpenTabs({ open, current, creating }: { open: string[]; current?: string; creating: boolean }) {
  const { close } = useConcept();
  const navigate = useNavigate();
  return (
    <nav className="ide-tabs" aria-label="Открытые задачи">
      <ul className="plain-list">
        {open.map((id) => TASKS.find((t) => t.id === id)!).map((t) => (
          <li key={t.id} className="ide-tab" data-current={t.id === current && !creating || undefined}>
            <Link to={`/tasks/${t.id}`} aria-current={t.id === current && !creating ? "page" : undefined} title={t.title}>{t.title}</Link>
            <BareButton className="ide-tab-close" aria-label={`Закрыть «${t.title}»`} onClick={() => {
              close(t.id);
              if (t.id === current) void navigate("/");
            }}>×</BareButton>
          </li>
        ))}
        {creating && <li className="ide-tab" data-current><Link to="/tasks?new=1" aria-current="page">Новая задача</Link></li>}
      </ul>
    </nav>
  );
}

function TaskWorkspace({ task, narrow }: { task: Task; narrow: boolean }) {
  const [params, setParams] = useSearchParams();
  const view = firstView(task, params.get("tab"), narrow);
  const tabs = [
    ...(narrow ? [{ id: "talk", label: "Агент", content: <Talk task={task} /> }] : []),
    { id: "plan", label: VIEWS.plan, content: <PlanView task={task} /> },
    { id: "changes", label: VIEWS.changes, content: <Changes task={task} marks={task.id === REVIEW.id} /> },
    { id: "checks", label: VIEWS.checks, content: <Checks task={task} /> },
    { id: "details", label: VIEWS.details, content: <p className="muted">{task.project}{task.key && `, ${task.key}`}. Изменена {ago(task.updatedAt)} назад.</p> },
  ];
  return (
    <div className="ide-task">
      <div className="ide-task-head">
        <h1 className="page-heading" tabIndex={-1}>{task.title}</h1>
        <p className="muted small">{saying(task)}</p>
      </div>
      <Cause task={task} />
      <div className="ide-task-body">
        <Tabs label="Разделы задачи" selected={view} onSelect={(id) => setParams({ tab: id }, { replace: true })} tabs={tabs} />
      </div>
      <Decision task={task} />
    </div>
  );
}

/** The first tab of the day: where you stopped, what waits, what happened without you. */
function Start() {
  const you = tasksOf("you").filter((t) => t.id !== REVIEW.id);
  return (
    <div className="ide-page ide-start">
      <h1 className="page-heading" tabIndex={-1}>С возвращением</h1>
      <section className="ide-resume" aria-label="Где вы остановились">
        <div>
          <p className="muted small">Вы остановились здесь</p>
          <h2>{REVIEW.title}</h2>
          <p className="small">Просмотрен 1 файл из 2. CI с тех пор зелёный, осталось решить, сливаем ли.</p>
        </div>
        <Link to={`/tasks/${REVIEW.id}`} className="button primary">Продолжить</Link>
      </section>
      <section aria-labelledby="start-you">
        <h2 id="start-you">Ещё ждут вас: {you.length}</h2>
        <ul className="plain-list">{you.map((t) => <li key={t.id}><TaskRow task={t} /></li>)}</ul>
      </section>
      <div className="ide-two">
        <section aria-labelledby="start-new">
          <h2 id="start-new">Пока вас не было</h2>
          <ul className="plain-list ide-checks">
            <li>Агент сделал серверную часть Apple Pay и взялся за кнопку</li>
            <li><Link to={`/tasks/${STUCK.id}`}>Выплаты</Link> не слились в dev</li>
            <li>Машина win-ws-07 пропала из сети</li>
          </ul>
        </section>
        <section aria-labelledby="start-work">
          <h2 id="start-work">Работают сейчас</h2>
          <ul className="plain-list">{tasksOf("working").filter((t) => t.state === "RUNNING").map((t) => <li key={t.id}><TaskRow task={t} /></li>)}</ul>
        </section>
      </div>
    </div>
  );
}
