import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import type { GitHubApp, SetupGuide } from "../../api/types";
import { BareButton, Button, buttonClass } from "../../ui/Button";
import { ExternalLink } from "../../ui/ExternalLink";
import { errorMessage } from "../../ui/errors";
import { FormAlert, Loading, PageError, PageHeading } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { Intro } from "../../ui/Intro";
import { boardIcon, doneIcon } from "../../ui/icons";
import { Kibi } from "../../ui/Kibi";
import { DURATION, play } from "../../ui/motion/motion";
import { useNotify } from "../../ui/notify";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useMe } from "../identity/api";
import { GitHubAppStatus, GitHubSettings } from "../integrations/GitHubSettings";
import { useGitHubManifest, useProjectIntegrations, useReachableRepositories } from "../integrations/api";
import { useIntegrations } from "../integrations/queries";
import { youtrackPlace } from "../integrations/youtrackPlace";
import { useProjects } from "../projects/api";
import { useEnrollment } from "../runners/AddRunner";
import { useTask } from "../tasks/api";
import { LIVE_MS, useDismissSetupGuide, useSetupGuide, useSetupProgress } from "./api";
import { CliStep, MachineStep } from "./MachineStep";
import { Trouble } from "./parts";
import { ProjectStep } from "./ProjectStep";
import { complete, doneCount, githubReady, nextOpen, stepFromQuery, type Machine, type Step, type StepId } from "./steps";
import { TaskStep } from "./TaskStep";
import "./setup.css";

/**
 * The Owner's way from an empty panel to the first finished task (KIN-282): six steps, each done when the real state says
 * so, one open at a time. It resumes at the first open step; any step can be opened or left for later.
 */
export function SetupGuidePage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const progress = useSetupProgress(LIVE_MS);
  const integrations = useIntegrations();
  const github = integrations.data?.github ?? null;
  const { steps, guide } = progress;
  // What the open step is drawn from arrives with the rest of the page, so the steps under it are not pushed down.
  const manifest = useGitHubManifest();
  const projects = useProjects();
  const choosing = guide !== undefined && !guide.repository && githubReady(github);
  const repositories = useReachableRepositories({ enabled: choosing });
  const loading = useFirstLoad(useSetupGuide(), integrations, manifest, projects, ...(choosing ? [repositories] : []));
  const [open, setOpen] = useState<StepId>();
  const enrollment = useEnrollment();
  const [started, setStarted] = useState(false);
  // Resume where the Owner left off, fixed once the state has loaded: a step that gets done shows its result instead of
  // jumping away. Setting state while rendering is React's "adjust on change".
  if (steps && !started) {
    setStarted(true);
    setOpen(stepFromQuery(params.get("step")) ?? nextOpen(steps));
  }
  const list = useRef<HTMLOListElement>(null);
  // Going on takes the focus to the step that opened: the button that was pressed is gone with the old one.
  const go = (id: StepId | undefined) => {
    setOpen(id);
    requestAnimationFrame(() => {
      const head = list.current?.querySelector<HTMLElement>(id ? `[data-step="${id}"] button` : "button");
      head?.focus({ preventScroll: true });
      head?.scrollIntoView?.({ block: "nearest" });
    });
  };

  if (!steps || !guide || loading) {
    return progress.error && !steps ? (
      <PageError title={t("setupGuide.title")} message={errorMessage(t, progress.error)} onRetry={progress.refetch} />
    ) : (
      <Loading />
    );
  }
  const finished = complete(steps);
  return (
    <div className="setup-guide">
      <div className="setup-welcome">
        <Kibi mood={finished ? "success" : "idle"} />
        <div>
          <PageHeading>{t(finished ? "setupGuide.allSetTitle" : "setupGuide.title")}</PageHeading>
          <p className="muted">{t(finished ? "setupGuide.allSetText" : "setupGuide.intro")}</p>
        </div>
      </div>
      {finished && <AllSet guide={guide} />}
      <section className="card flat setup-card" aria-labelledby="setup-count">
        <p id="setup-count" className="setup-count" aria-live="polite">
          {t("setupGuide.progress", { done: doneCount(steps), total: steps.length })}
        </p>
        <ol ref={list} className="plain-list setup-steps">
          {steps.map((s, i) => (
            <StepRow
              key={s.id}
              step={s}
              number={i + 1}
              open={open === s.id}
              onToggle={() => setOpen(open === s.id ? undefined : s.id)}
              fact={<Fact step={s} github={github} guide={guide} machine={progress.machine} />}
            >
              {!s.done && <Why step={s.id as Exclude<StepId, "owner">} />}
              <StepBody enrollment={enrollment} step={s} steps={steps} github={github} guide={guide} machine={progress.machine} onOpen={go} />
              <Next steps={steps} step={s} onGo={go} />
            </StepRow>
          ))}
        </ol>
      </section>
      <Later guide={guide} youtrack={!!integrations.data?.youtrack} />
      {!finished && !guide.dismissed && <DismissGuide />}
    </div>
  );
}

/** What a step is for, in a sentence; the longer explanation is behind "Learn more" (KIN-681). */
function Why({ step }: { step: Exclude<StepId, "owner"> }) {
  const { t } = useTranslation();
  const more = step === "github" || step === "machine" || step === "cli" ? t(`setupGuide.why_${step}More`) : undefined;
  return <Intro text={t(`setupGuide.why_${step}`)} more={more} />;
}

/** One step: its mark, its name with what is known about it, and its content while it is open. */
function StepRow({ step, number, open, onToggle, fact, children }: {
  step: Step;
  number: number;
  open: boolean;
  onToggle: () => void;
  fact: ReactNode;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const mark = useRef<HTMLSpanElement>(null);
  const cheer = useRef<HTMLDivElement>(null);
  // Only a step that got done in front of the reader is celebrated.
  const [was, setWas] = useState(step.done);
  const [justDone, setJustDone] = useState(false);
  if (was !== step.done) {
    setWas(step.done);
    setJustDone(step.done);
  }
  useLayoutEffect(() => {
    if (!justDone) return;
    for (const el of [mark.current, cheer.current]) if (el) play(el, { opacity: 0, transform: "scale(0.8)" }, DURATION.slow);
  }, [justDone]);
  const panel = `setup-panel-${step.id}`;
  const name = t(step.done ? `setupGuide.done_${step.id}` : `setupGuide.step_${step.id}`);
  const head = (
    <>
      <span className="setup-step-name">{name}</span>
      <span className="visually-hidden">{t(step.done ? "setupGuide.status_done" : "setupGuide.status_todo")}</span>
    </>
  );
  return (
    <li data-step={step.id} data-state={step.done ? "done" : open ? "open" : "todo"}>
      <span ref={mark} className="setup-mark" aria-hidden="true">
        {step.done ? <Icon of={doneIcon} size={16} /> : number}
      </span>
      <div className="setup-step">
        <h2 className="heading-text">
          {step.id === "owner" ? (
            head
          ) : (
            <BareButton className="setup-step-toggle" aria-expanded={open} aria-controls={open ? panel : undefined} onClick={onToggle}>
              {head}
            </BareButton>
          )}
        </h2>
        {(step.done || !open) && <p className="setup-fact muted">{fact}</p>}
        {open && (
          <div id={panel} className="setup-panel">
            {justDone && (
              <div ref={cheer} className="setup-cheer">
                <Kibi mood="success" />
                <output>{t("setupGuide.stepDone")}</output>
              </div>
            )}
            {children}
          </div>
        )}
      </div>
    </li>
  );
}

type Facts = { step: Step; github: GitHubApp | null; guide: SetupGuide; machine: Machine | undefined };

/** A done step in a few words of its own; an open one says what it is for. */
function Fact({ step, github, guide, machine }: Facts) {
  const { t } = useTranslation();
  const me = useMe(true);
  const projects = useProjects();
  if (!step.done) return t(`setupGuide.short_${step.id as Exclude<StepId, "owner">}`);
  const project = projects.data?.find((p) => p.id === guide.repository?.projectId)?.name ?? "";
  switch (step.id) {
    case "owner":
      return me.data?.login;
    case "github":
      return github?.installations?.map((i) => i.account).join(", ");
    case "project":
      return t("setupGuide.fact_project", { repo: guide.repository!.fullName, project, branch: guide.repository!.integrationBranch });
    case "machine":
      return machine?.runner.hostname;
    case "cli":
      return machine?.runner.clis
        ?.filter((c) => c.installed && c.login === "signed_in")
        .map((c) => ({ claude: "Claude Code", codex: "Codex" })[c.name as string] ?? c.name)
        .join(", ");
    case "task":
      return t("setupGuide.fact_task");
  }
}

function StepBody({ step, steps, github, guide, machine, enrollment, onOpen }: Facts & { steps: Step[]; enrollment: ReturnType<typeof useEnrollment>; onOpen: (id: StepId) => void }) {
  switch (step.id) {
    case "owner":
      return null;
    case "github":
      return <GitHubStep app={github} done={step.done} />;
    case "project":
      return <ProjectStep github={github} guide={guide} onOpen={onOpen} />;
    case "machine":
      return <MachineStep machine={machine} projectId={guide.repository?.projectId} done={step.done} enrollment={enrollment} />;
    case "cli":
      return <CliStep machine={machine} onOpen={onOpen} />;
    case "task":
      return step.done ? null : <TaskStep steps={steps} guide={guide} onOpen={onOpen} />;
  }
}

/** Step 2: the App of KIN-280 in one click, by hand as the other way; then where it is installed. */
function GitHubStep({ app, done }: { app: GitHubApp | null; done: boolean }) {
  const { t } = useTranslation();
  return (
    <>
      {app ? <GitHubAppStatus app={app} fold /> : <GitHubSettings />}
      {!done && (
        <Trouble
          docs="troubleshooting/#github"
          causes={app ? [t("setupGuide.cause_install"), t("setupGuide.cause_orgOwner")] : [t("setupGuide.cause_invalidApp"), t("setupGuide.cause_orgOwner"), t("setupGuide.cause_closedTab")]}
        />
      )}
      {app && (
        <p>
          <Link to="/integrations">{t("setupGuide.manageIntegrations")}</Link>
        </p>
      )}
    </>
  );
}

/** On to the next open step: the main thing once this one is done, a quiet "later" before. */
function Next({ steps, step, onGo }: { steps: Step[]; step: Step; onGo: (id: StepId | undefined) => void }) {
  const { t } = useTranslation();
  const next = nextOpen(steps, step.id);
  if (complete(steps) || !next) return null;
  return (
    <div className="form-actions setup-next">
      <Button variant={step.done ? "primary" : "ghost"} onClick={() => onGo(next)}>
        {t(step.done ? "setupGuide.continue" : "setupGuide.skip")}
      </Button>
    </div>
  );
}

/** The first task reached its pull request: what is there, and what a person decides next. */
function AllSet({ guide }: { guide: SetupGuide }) {
  const { t } = useTranslation();
  const task = useTask(guide.sampleTaskId, guide.sampleTaskId !== "").data;
  const request = task?.pullRequests?.find((p) => p.url);
  return (
    <div className="form-actions setup-all-set">
      {task && (
        <Link className={buttonClass("primary")} to={`/tasks/${encodeURIComponent(task.task.id)}`}>
          {t("setupGuide.sampleOpen")}
        </Link>
      )}
      {request?.url && (
        <ExternalLink className={buttonClass()} href={request.url}>
          {t("setupGuide.openPullRequest")}
        </ExternalLink>
      )}
      <Link className={buttonClass(task ? "secondary" : "primary")} to="/board">
        <Icon of={boardIcon} />
        {t("setupGuide.toBoard")}
      </Link>
    </div>
  );
}

/** What the first task does not need. */
function Later({ guide, youtrack }: { guide: SetupGuide; youtrack: boolean }) {
  const { t } = useTranslation();
  const projectId = guide.repository?.projectId ?? "";
  const link = useProjectIntegrations(projectId, youtrack && projectId !== "").data;
  const project = useProjects().data?.find((p) => p.id === projectId);
  // Connected, but the project has no link yet: the way to choose it (KIN-322).
  const canLink = youtrack && !!project && link?.youtrackProject === "";
  return (
    <section className="setup-later" aria-labelledby="setup-later">
      <h2 id="setup-later" className="heading-text">{t("setupGuide.laterTitle")}</h2>
      <ul className="plain-list touch-links">
        {([["/settings/telegram", "laterTelegram"], ["/integrations", "laterYouTrack"], ["/users", "laterPeople"]] as const).map(([to, key]) => (
          <li key={to}>
            <Link to={to}>{t(`setupGuide.${key}`)}</Link> <span className="muted">{t(`setupGuide.${key}Why`)}</span>
            {key === "laterYouTrack" && canLink && (
              <div className="setup-later-link">
                <Link className={buttonClass("secondary", "sm")} to={youtrackPlace(project.id)}>
                  {t("setupGuide.laterYouTrackLink", { project: project.name })}
                </Link>
                {!guide.hasPullRequest && <p className="muted small">{t("setupGuide.laterYouTrackSample")}</p>}
              </div>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

/** Hides the reminders in the menu and on the Overview for the whole installation; the guide stays in Settings. */
function DismissGuide() {
  const { t } = useTranslation();
  const dismiss = useDismissSetupGuide();
  const navigate = useNavigate();
  const notify = useNotify();
  const [error, setError] = useState<string>();
  return (
    <div className="setup-dismiss">
      <FormAlert message={error} />
      <Button
        variant="ghost"
        loading={dismiss.isPending}
        loadingText={t("form.submitting")}
        onClick={() => {
          setError(undefined);
          dismiss.mutate(undefined, {
            onSuccess: () => {
              notify(t("setupGuide.dismissed"));
              void navigate("/");
            },
            onError: (err) => setError(errorMessage(t, err)),
          });
        }}
      >
        {t("setupGuide.dismiss")}
      </Button>
      <p className="muted">{t("setupGuide.hintDismiss")}</p>
    </div>
  );
}
