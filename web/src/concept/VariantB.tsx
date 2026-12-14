// KIN-373, variant B "Спокойный стол": one list of what goes on and one document about the chosen task, read from top to bottom. The
// agent comes when called.
import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { BrandLogo } from "../ui/BrandLogo";
import { Button, IconButton } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { Icon } from "../ui/Icon";
import { agentIcon, boardIcon, closedIcon, inboxIcon, machinesIcon, moreIcon, projectsIcon, searchIcon, settingsIcon } from "../ui/icons";
import { useMediaQuery } from "../ui/useMediaQuery";
import { GROUPS, REVIEW, saying, tasksOf, WAITING, WORKING, type Group, type Task } from "./model";
import { Cause, Changes, Checks, Decision, LogView, NewTask, NewTaskLink, PlacePage, PlanView, SearchEverywhere, Talk, TaskRow, Todo, useNewTask, useTaskAt } from "./parts";
import { changesOf } from "./samples";
import { Splitter } from "./Splitter";
import { useConcept, useKeys, useKept } from "./state";

const MENU = [
  { to: "/", icon: inboxIcon, name: "Сейчас" },
  { to: "/board", icon: boardIcon, name: "Доска" },
  { to: "/projects", icon: projectsIcon, name: "Проекты" },
  { to: "/machines", icon: machinesIcon, name: "Машины" },
  { to: "/agents", icon: agentIcon, name: "Агенты" },
  { to: "/settings", icon: settingsIcon, name: "Настройки" },
];
const LISTED: Group[] = ["you", "working", "next"];

export function VariantB() {
  const { pathname } = useLocation();
  const navigate = useNavigate();
  const creating = useNewTask();
  const wide = useMediaQuery("(min-width: 1024px)");
  const at = useTaskAt(pathname);
  const here = pathname === "/" || pathname === "/tasks" || pathname === "/inbox";
  // A wide screen always shows a task: the one the person stopped at.
  const task = at ?? (here && wide ? REVIEW : undefined);
  const [list, setList] = useKept("list", 360);
  const [right, setRight] = useKept("b-right", 400);
  const [agentOn, setAgentOn] = useState<string | null>(null);
  const [search, setSearch] = useState(false);
  const agent = task !== undefined && agentOn === task.id;
  const toggle = () => setAgentOn(agent || !task ? null : task.id);
  const order = LISTED.flatMap((g) => tasksOf(g));
  const move = (by: number) => {
    const next = order[order.findIndex((t) => t.id === task?.id) + by];
    if (next) void navigate(`/tasks/${next.id}`);
  };
  useKeys({ "Alt+2": toggle, "Alt+ArrowDown": () => move(1), "Alt+ArrowUp": () => move(-1), search: () => setSearch(true) });
  const listed = here || at !== undefined || creating;

  return (
    <div className="ide ide-b">
      <nav className="ide-menu" aria-label="Разделы">
        {wide && <BrandLogo />}
        {wide && <Button variant="ghost" size="sm" className="ide-menu-find" icon={<Icon of={searchIcon} size={16} />} onClick={() => setSearch(true)}>Найти <kbd>Ctrl K</kbd></Button>}
        {MENU.filter((m) => wide || ["/", "/board", "/projects", "/settings"].includes(m.to)).map((m) => (
          <Link key={m.to} to={m.to} className="ide-rail-link" aria-current={(m.to === "/" ? listed : pathname === m.to) ? "page" : undefined}>
            <Icon of={!wide && m.to === "/settings" ? moreIcon : m.icon} size={20} /> <span>{!wide && m.to === "/settings" ? "Ещё" : m.name}</span>
            {m.to === "/" && <span className="ide-count">{WAITING}</span>}
          </Link>
        ))}
      </nav>
      {listed && (wide || (!at && !creating)) && (
        <section id="ide-list" className="ide-list" style={wide ? { width: list } : undefined} aria-label="Что происходит">
          <div className="ide-list-head">
            {wide ? <h2>Сейчас</h2> : <h1 className="page-heading" tabIndex={-1}>Сейчас</h1>}
            <div className="actions">
              {!wide && <IconButton label="Найти" icon={<Icon of={searchIcon} />} onClick={() => setSearch(true)} />}
              <NewTaskLink small />
            </div>
          </div>
          {LISTED.map((g) => (
            <div key={g}>
              <h3>{GROUPS.find((x) => x.id === g)!.label} <span className="muted">{tasksOf(g).length}</span></h3>
              <ul className="plain-list">{tasksOf(g).map((t) => <li key={t.id}><TaskRow task={t} current={wide && !creating && t.id === task?.id} /></li>)}</ul>
            </div>
          ))}
          {wide && <Splitter label="Ширина списка" controls="ide-list" side="left" size={list} first={360} min={280} max={520} onSize={setList} onClose={() => setList(280)} />}
        </section>
      )}
      <main key={task?.id /* a new task starts at its top */} id="main" className="ide-main" tabIndex={-1} hidden={!wide && here && !creating}>
        {creating ? <div className="ide-doc"><h1 className="page-heading" tabIndex={-1}>Новая задача</h1><NewTask onDone={() => history.back()} /></div>
          : task ? <Document key={task.id} task={task} stopped={!at} wide={wide} agent={agent} onAgent={toggle} />
          : <div className="ide-doc"><PlacePage pathname={pathname} variant="b" /></div>}
      </main>
      {agent && wide && (
        <aside id="ide-right" className="ide-right" style={{ width: right }} aria-label="Агент">
          <Splitter label="Ширина панели агента" controls="ide-right" side="right" size={right} first={400} min={320} max={640} onSize={setRight} onClose={toggle} />
          <div className="ide-panel-head"><h2>Агент</h2><Button variant="ghost" size="sm" onClick={toggle}>Закрыть</Button></div>
          <Talk task={task} />
        </aside>
      )}
      {agent && !wide && <Dialog title="Агент" onClose={toggle} size="lg"><Talk task={task} /></Dialog>}
      {search && <SearchEverywhere onClose={() => setSearch(false)} />}
    </div>
  );
}

/** One task as a page to read: what is asked of you, what was done, what proves it, how it went. */
function Document({ task, stopped, wide, agent, onAgent }: { task: Task; stopped: boolean; wide: boolean; agent: boolean; onAgent: () => void }) {
  const { said } = useConcept();
  const working = task.id === WORKING.id;
  return (
    <div className="ide-doc">
      {!wide && <p><Link to="/" className="line"><Icon of={closedIcon} size={16} className="ide-flip" /> Сейчас</Link></p>}
      {stopped && <p className="ide-new"><span>Вы остановились здесь, просмотрен 1 файл из 2</span></p>}
      <div className="ide-doc-head">
        <div className="stack">
          <h1 className="page-heading" tabIndex={-1}>{task.title}</h1>
          <p className="muted">{task.project}{task.key && `, ${task.key}`}. {saying(task)}{saying(task).endsWith("?") ? "" : "."}</p>
        </div>
        <Button size="sm" aria-expanded={agent} icon={<Icon of={agentIcon} size={16} />} onClick={onAgent}>{agent ? "Скрыть агента" : "Спросить агента"}</Button>
      </div>
      <Cause task={task} />
      <Decision task={task} />
      {(said[task.id]?.length ?? 0) > 0 && !agent && <output className="small">Сообщение у агента.</output>}
      {working && (
        <section aria-labelledby="doc-now">
          <h2 id="doc-now">Чем занят агент</h2>
          <Todo />
        </section>
      )}
      {changesOf(task.title).length > 0 && (
        <section aria-labelledby="doc-changes">
          <h2 id="doc-changes">Что изменилось в коде</h2>
          <Changes task={task} marks={task.id === REVIEW.id} />
        </section>
      )}
      {(task.prs.length > 0 || task.steps.some((s) => s.tests)) && (
        <section aria-labelledby="doc-checks">
          <h2 id="doc-checks">Чем это проверено</h2>
          <Checks task={task} />
        </section>
      )}
      <section aria-labelledby="doc-plan">
        <h2 id="doc-plan">План</h2>
        <PlanView task={task} />
      </section>
      {working && <details className="ide-thinks"><summary>Журнал</summary><LogView /></details>}
    </div>
  );
}
