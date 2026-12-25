import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { Icon } from "../../ui/Icon";
import { queuesIcon, stopIcon } from "../../ui/icons";
import { Spinner } from "../../ui/Spinner";
import { useMe } from "../identity/api";
import { useStopRun, type RunStream } from "./api";
import { own } from "./text";

const WAIT_KEY = {
  no_runner: "projectChat.run.wait_no_runner",
  runners_busy: "projectChat.run.wait_runners_busy",
  no_agent: "projectChat.run.wait_no_agent",
} as const;

/** What the current run is doing, in words. */
export function useRunWords() {
  const { t } = useTranslation();
  return (run: RunStream, everywhere = false) => {
    if (run.state !== "waiting") return t("projectChat.run.working");
    const why = own(WAIT_KEY, run.wait);
    if (everywhere && why === "no_runner") return t("projectChat.main.wait_no_runner");
    return why ? t(WAIT_KEY[why]) : t("projectChat.run.waiting");
  };
}

const TODO_KEY = { no_runner: "projectChat.notice.waits_machine_todo", no_agent: "projectChat.notice.waits_agent_todo" } as const;

/** The way to the machines, for who manages them; others are told who does. */
export function MachinesWay() {
  const { t } = useTranslation();
  const role = useMe(false).data?.role;
  if (!role) return null;
  return role === "owner"
    ? <Link className="tap-link chat-task-link" to="/machines">{t("projectChat.main.machines")}</Link>
    : <span>{t("projectChat.run.askOwner")}</span>;
}

/** KIN-658: a run that waits for a machine or its AI program: the words are kept, what to do, and where. */
export function RunTodo({ run }: { run: RunStream }) {
  const { t } = useTranslation();
  const why = own(TODO_KEY, run.wait);
  if (run.state !== "waiting" || !why) return null;
  return (
    <div className="stack chat-uncovered">
      <p className="chat-plain-text small run-todo">{t("projectChat.run.saved")} {t(TODO_KEY[why])}</p>
      <p className="small run-todo"><MachinesWay /></p>
    </div>
  );
}

/**
 * The orchestrator is busy: the reason it waits, or that it works, and the way to stop it (KIN-576). The composer below
 * stays usable the whole time: what is written meanwhile is answered next.
 */
export function RunLine({ projectId, run, onStopped }: {
  projectId: string | null;
  run: RunStream;
  /** `over`: the answer had ended by itself before the tap arrived. */
  onStopped: (over: boolean) => void;
}) {
  const { t } = useTranslation();
  const words = useRunWords();
  const stop = useStopRun(projectId);
  // The promise, not the callbacks of mutate(): those are dropped when this line goes as the stop lands.
  return (
    <div className="row run-line">
      <p className="line run-line-words muted">
        {run.state === "waiting" ? <Icon of={queuesIcon} size={16} /> : <Spinner size="sm" />}
        <span>{words(run, projectId === null)}</span>
      </p>
      <Button variant="ghost" size="sm" icon={<Icon of={stopIcon} />} disabled={stop.isPending}
        onClick={() => void stop.mutateAsync(run.runId!).then((m) => onStopped(!m), () => undefined /* said below */)}>
        {t("chat.stop")}
      </Button>
      {stop.isError && <p className="chat-plain-text small run-line-error" role="alert">{errorMessage(t, stop.error)}</p>}
    </div>
  );
}
