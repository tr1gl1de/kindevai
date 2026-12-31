import { useEffect, useId, useState, type KeyboardEvent, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import type { ChatCommand, ChatCommandTask, ProjectChatMessage } from "../../api/types";
import type { ComposerSuggest } from "../../ui/Composer";
import { Icon } from "../../ui/Icon";
import { infoIcon, queuesIcon, tasksIcon } from "../../ui/icons";
import { useChatCommands, type ChatScope } from "./api";
import { TaskLink } from "./TaskLink";
import { clip, own } from "./text";

/**
 * Commands of the orchestrator's chat. The platform parses and runs them (internal/orchestrator/domain/command.go); this
 * page only offers the server's catalogue while a name is being typed, and words the platform's replies.
 */

/** What each command does, in the person's language; a command this page does not know keeps the server's words. */
const ABOUT = {
  help: "projectChat.commands.help",
  tasks: "projectChat.commands.tasks",
  waiting: "projectChat.commands.waiting",
  new: "projectChat.commands.new",
  report: "projectChat.commands.report",
  clear: "projectChat.commands.clear",
} as const;

function useAbout() {
  const { t } = useTranslation();
  return (c: ChatCommand) => {
    const known = own(ABOUT, c.name);
    return known ? t(ABOUT[known]) : clip(c.description, 200);
  };
}

/** "/name" and, for a command that needs one, the word for its text. */
function CommandName({ command: c }: { command: ChatCommand }) {
  const { t } = useTranslation();
  return (
    <span className="command-name">
      /{clip(c.name, 32)}
      {c.argument && <span className="command-arg"> {t("projectChat.commands.arg")}</span>}
    </span>
  );
}

/**
 * The name being typed: a slash as the very first character and the letters after it, nothing else yet. As the server
 * reads a command (ParseCommand), but only while the name is not over: a space ends it, and the list with it.
 */
const TYPING = /^\/([A-Za-z][A-Za-z0-9_-]*)?$/;

/**
 * The list of commands for the composer (ui/Composer `suggest`): open while a name is typed after a slash at the start,
 * narrowed to the names that begin so. The arrows walk it round, Enter or Tab takes the command into the field (with a
 * space when it needs a text) instead of sending, Escape closes it until the text changes, and a tap does what Enter
 * does. A command typed in full that needs no text is sent by Enter at once.
 */
export function useCommandMenu(projectId: ChatScope, text: string, setText: (text: string) => void, box: RefObject<HTMLTextAreaElement | null>): ComposerSuggest {
  const { t } = useTranslation();
  const id = useId();
  const about = useAbout();
  const typed = TYPING.exec(text);
  const prefix = typed ? (typed[1] ?? "").toLowerCase() : undefined;
  const commands = useChatCommands(projectId, text.startsWith("/")).data;
  // Closed by hand for exactly these words: any change of them opens it again.
  const [closedAt, setClosedAt] = useState<string>();
  if (closedAt !== undefined && closedAt !== text) setClosedAt(undefined); // the same words typed later are offered again
  const [at, setAt] = useState({ prefix: "", index: 0 });
  const found = prefix === undefined || closedAt === text ? [] : (commands ?? []).filter((c) => c.name.startsWith(prefix));
  const open = found.length > 0;
  const index = at.prefix === prefix ? Math.min(at.index, found.length - 1) : 0;
  const current = found[index];
  const optionId = (c: ChatCommand) => `${id}-${c.name}`;
  const activeId = current && optionId(current);

  useEffect(() => {
    // jsdom has no layout, so no scrollIntoView.
    if (activeId) document.getElementById(activeId)?.scrollIntoView?.({ block: "nearest" });
  }, [activeId]);

  const move = (to: number) => setAt({ prefix: prefix ?? "", index: (to + found.length) % found.length });
  const take = (c: ChatCommand) => {
    const next = `/${c.name}${c.argument ? " " : ""}`;
    setText(next);
    setClosedAt(next);
    box.current?.focus();
  };
  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // 229: the key went to an input method (as in ui/Composer).
    if (!open || !current || e.nativeEvent.isComposing || e.keyCode === 229 || e.altKey) return false;
    switch (e.key) {
      case "ArrowDown":
        move(index + 1);
        return true;
      case "ArrowUp":
        move(index - 1);
        return true;
      case "Escape":
        setClosedAt(text);
        return true;
      case "Enter":
      case "Tab":
        if (e.shiftKey || e.ctrlKey || e.metaKey) return false; // a new line, the way back, Send everywhere
        // Typed in full and complete as it is: Enter means "run it".
        if (e.key === "Enter" && current.name === prefix && !current.argument) return false;
        take(current);
        return true;
      default:
        return false;
    }
  };

  return {
    open,
    id,
    activeId,
    onKeyDown,
    list: (
      <>
        {/* Mounted before there is anything to say, or a screen reader may not say it. */}
        <output className="visually-hidden">{open ? t("projectChat.commands.found", { count: found.length }) : ""}</output>
        {open && (
          // The field keeps the focus (aria-activedescendant), so the list is not left by a press on it.
          // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role, jsx-a11y/no-static-element-interactions, jsx-a11y/interactive-supports-focus -- a native select cannot stand open over a text field (APG combobox); the keys are the field's
          <div id={id} role="listbox" aria-label={t("projectChat.commands.label")} className="command-menu" onMouseDown={(e) => e.preventDefault()}>
            {found.map((c, i) => (
              // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role, jsx-a11y/click-events-have-key-events, jsx-a11y/interactive-supports-focus -- an option of that list: the field takes its keys
              <div key={c.name} id={optionId(c)} role="option" aria-selected={i === index} className="command-option"
                onClick={() => take(c)} onPointerMove={() => i !== index && move(i)}>
                <CommandName command={c} />
                <span className="command-about">{about(c)}</span>
              </div>
            ))}
          </div>
        )}
      </>
    ),
  };
}

const REPLY = {
  command_help: "projectChat.commands.reply.help",
  command_unknown: "projectChat.commands.reply.unknown",
  command_unavailable: "projectChat.commands.reply.unavailable",
  command_usage: "projectChat.commands.reply.usage",
  command_held: "projectChat.commands.reply.held",
  command_tasks: "projectChat.commands.reply.tasks",
  command_waiting: "projectChat.commands.reply.waiting",
  chat_cleared: "projectChat.commands.reply.cleared",
} as const;
const EMPTY = { command_tasks: "projectChat.commands.reply.noTasks", command_waiting: "projectChat.commands.reply.noWaiting" } as const;
/** What stands under the headline: what to do next, or what it means. */
const MORE = {
  command_unknown: "projectChat.commands.reply.unknownTodo",
  command_usage: "projectChat.commands.reply.usageExample",
  command_held: "projectChat.commands.reply.heldAbout",
  chat_cleared: "projectChat.commands.reply.clearedAbout",
} as const;
/** The owner's states of a task (workflow OwnerState), in the words the board uses. */
const GROUP = {
  preparing: "tasks.owner_preparing",
  waiting: "tasks.owner_waits",
  working: "tasks.owner_working",
  done: "tasks.owner_done",
  failed: "tasks.owner_failed",
  closed: "tasks.owner_closed",
} as const;

/** The code of a platform line that answers a command, when this page knows it. */
export const commandReply = (m: ProjectChatMessage) => own(REPLY, m.code);

/** The name as it was typed, with its slash. The server let only a plain word through; it is shown as text all the same. */
const typedName = (m: ProjectChatMessage) => `/${clip(m.params?.command ?? "", 32)}`;

/** The headline of a reply to a command, or nothing for any other line. */
export function useCommandHeadline() {
  const { t } = useTranslation();
  return (m: ProjectChatMessage): string | undefined => {
    const code = commandReply(m);
    if (!code) return undefined;
    const none = own(EMPTY, code);
    return none && !m.params?.tasks?.length ? t(EMPTY[none]) : t(REPLY[code], { command: typedName(m) });
  };
}

/**
 * The platform's reply to a command, by its code: the server's English `text` is never shown for a code known here. The
 * titles of tasks are other people's text; their ids are the server's own, so they may be links.
 */
export function CommandReply({ message: m, projectId, projects }: {
  message: ProjectChatMessage;
  projectId: ChatScope;
  /** The chat over all projects: the names of the projects, to say where a task is. */
  projects?: Map<string, string>;
}) {
  const { t } = useTranslation();
  const headline = useCommandHeadline();
  const code = commandReply(m)!;
  const more = own(MORE, code);
  const tasks = m.params?.tasks ?? [];
  return (
    <div className="chat-notice">
      <Icon of={code === "command_tasks" ? tasksIcon : code === "command_waiting" ? queuesIcon : infoIcon} size={20} className="chat-notice-icon" />
      <div className="stack chat-notice-body">
        <p className="row chat-notice-head">{headline(m)}</p>
        {more && <p className="chat-plain-text small">{t(MORE[more], { command: typedName(m) })}</p>}
        {code === "command_help" && <CommandList projectId={projectId} fallback={m.text} />}
        {tasks.length > 0 && (
          <ul className="command-tasks">
            {tasks.map((task) => <TaskLine key={task.id} task={task} project={task.projectId ? projects?.get(task.projectId) : undefined} />)}
          </ul>
        )}
        {tasks.length > 0 && m.params?.more && <p className="muted small">{t("projectChat.commands.reply.more")}</p>}
      </div>
    </div>
  );
}

function TaskLine({ task, project }: { task: ChatCommandTask; project?: string }) {
  const { t } = useTranslation();
  const group = own(GROUP, task.group);
  return (
    <li className="command-task">
      {task.key && <span className="command-task-key muted">{clip(task.key, 64)}</span>}
      <TaskLink id={task.id} title={task.title} />
      {(group || project) && (
        <span className="command-task-facts muted small">
          {group && <span>{t(GROUP[group])}</span>}
          {project && <span>{clip(project, 80)}</span>}
        </span>
      )}
    </li>
  );
}

/** What `/help` answers with: the chat's catalogue as it is now. Until it is read, the server's own words. */
function CommandList({ projectId, fallback }: { projectId: ChatScope; fallback: string }) {
  const about = useAbout();
  const commands = useChatCommands(projectId, true);
  if (!commands.data) return commands.isPending ? null : <p className="chat-plain-text small">{fallback}</p>;
  return (
    <ul className="command-help">
      {commands.data.map((c) => (
        <li key={c.name} className="command-help-line">
          <CommandName command={c} />
          <span className="command-about">{about(c)}</span>
        </li>
      ))}
    </ul>
  );
}
