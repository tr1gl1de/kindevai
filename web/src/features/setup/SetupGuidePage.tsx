import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate, useSearchParams } from "react-router";
import type { Project, Runner } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { CopyButton } from "../../ui/CopyButton";
import { SelectField } from "../../ui/Field";
import { ErrorState, FormAlert, Loading, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { Kibi } from "../../ui/Kibi";
import { useNotify } from "../../ui/notify";
import { useIntegrations, useProjectIntegrations } from "../integrations/api";
import { GitHubAppStatus, GitHubSettings } from "../integrations/GitHubSettings";
import { AddRepository, Repositories } from "../integrations/ProjectIntegrationsPanel";
import { useProjects } from "../projects/api";
import { NewProjectForm } from "../projects/ProjectsPage";
import { enrollCommand, needsHttpsForRemote, useCreateEnrollmentToken, useRunnerAction, useRunners } from "../runners/api";
import { ProjectsForm } from "../runners/RunnerPage";
import { useTelegramSettings } from "../telegram/api";
import { TelegramLinkSection } from "../telegram/TelegramLinkSection";
import { SettingsForm as TelegramSettingsForm } from "../telegram/TelegramSettingsPage";
import { RUNNER_POLL_MS, useDismissSetupGuide, useSetupGuide, useSetupProgress } from "./api";
import { doneCount, firstIncomplete, nextAfter, stepFromQuery, stepIds, stepStatus, type Step, type StepId, type StepStatus } from "./steps";

const doneKey = (steps: Step[]) => steps.map((s) => (s.done ? "1" : "0")).join("");
import "./setup.css";

const statusTone: Record<StepStatus, Tone> = { done: "success", skipped: "warning", current: "info", todo: "neutral" };

/** The one-line runner install (install.sh asks for the enrollment token on the terminal, never on the command line). */
export function installRunnerCommand(origin = window.location.origin): string {
  return `curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server ${origin}`;
}

/**
 * The Mini App address for @BotFather: the --public-url origin, never the address this browser happens to use
 * (KIN-162). Telegram opens Mini Apps only over HTTPS, so without an HTTPS public URL there is none.
 */
export function miniAppAddress(publicUrl: string): string | null {
  if (!publicUrl) return null;
  try {
    const u = new URL(publicUrl);
    return u.protocol === "https:" ? `${u.origin}/` : null;
  } catch {
    return null;
  }
}

/**
 * Owner-only first-run setup guide (KIN-146): project, repository, runner and Telegram bot, each done/skipped from the
 * real state. It resumes at the first open step; every step can be skipped and revisited.
 */
export function SetupGuidePage() {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const [current, setCurrent] = useState<number | null>(null);
  const [visited, setVisited] = useState<Set<number>>(() => new Set());
  const [moved, setMoved] = useState(false); // the Owner chose a step: focus follows it (not on page load)
  // The last derived steps: while a new read is in flight (e.g. the repositories of a just-created project) the
  // panel keeps showing them instead of unmounting into a spinner.
  const [kept, setKept] = useState<Step[] | null>(null);
  const runnerIndex = stepIds.indexOf("runner");
  const waitingForRunner = current === runnerIndex && kept !== null && !kept[runnerIndex]!.done;
  const progress = useSetupProgress(waitingForRunner ? RUNNER_POLL_MS : undefined);
  if (progress.steps && doneKey(progress.steps) !== (kept && doneKey(kept))) setKept(progress.steps);
  const steps = progress.steps ?? kept;

  // Resume where the Owner left off: the first step that is not done (fixed once the state has loaded, so finishing
  // a step shows its result instead of jumping away). Setting state while rendering is React's "adjust on change".
  // A checklist link (/setup?step=<id>, KIN-162) opens that step instead.
  if (steps && current === null) setCurrent(stepFromQuery(params.get("step")) ?? firstIncomplete(steps));

  if (progress.error && !steps) return <ErrorState message={errorMessage(t, progress.error)} onRetry={progress.refetch} />;
  if (!steps || current === null) return <Loading />;

  const go = (i: number) => {
    setVisited((v) => new Set(v).add(current));
    setCurrent(i);
    setMoved(true);
  };
  const allDone = doneCount(steps) === steps.length;

  return (
    <div className="setup-guide">
      <div className="setup-welcome">
        <Kibi mood={allDone ? "success" : "idle"} />
        <div>
          <PageHeading>{t("setupGuide.title")}</PageHeading>
          <p className="setup-tagline">{t("setupGuide.tagline")}</p>
          <p>{t("setupGuide.intro")}</p>
        </div>
      </div>
      <p className="setup-count" aria-live="polite">
        {t("setupGuide.progress", { done: doneCount(steps), total: steps.length })}
      </p>
      <nav aria-label={t("setupGuide.stepsLabel")}>
        <ol className="setup-steps">
          {steps.map((s, i) => {
            const st = stepStatus(steps, i, current, visited);
            return (
              <li key={s.id}>
                <button type="button" className="setup-step" aria-current={i === current ? "step" : undefined} onClick={() => go(i)}>
                  <span className="setup-step-number" aria-hidden="true">
                    {i + 1}
                  </span>
                  <span className="setup-step-name">{t(`setupGuide.step_${s.id}`)}</span>
                  <Badge tone={statusTone[st]}>{t(`setupGuide.status_${st}`)}</Badge>
                </button>
              </li>
            );
          })}
        </ol>
      </nav>
      {current === -1 ? <AllSet focus={moved} /> : <StepPanel key={steps[current]!.id} steps={steps} index={current} onGo={go} focus={moved} />}
      <DismissGuide />
    </div>
  );
}

function StepPanel({ steps, index, onGo, focus }: { steps: Step[]; index: number; onGo: (i: number) => void; focus: boolean }) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  // Moving between steps moves focus to the new step's heading (not on page load: the page heading leads).
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);
  const step = steps[index]!;
  const next = nextAfter(steps, index);
  return (
    <section className="card setup-panel" aria-labelledby="setup-step-title">
      <h2 id="setup-step-title" ref={heading} tabIndex={-1}>
        {t("setupGuide.stepTitle", { n: index + 1, name: t(`setupGuide.step_${step.id}`) })}
      </h2>
      <p className="muted">{t(`setupGuide.why_${step.id}`)}</p>
      {step.done && <p className="setup-done">{t(`setupGuide.done_${step.id}`)}</p>}
      <StepBody id={step.id} done={step.done} onGo={onGo} />
      <div className="form-actions setup-nav">
        {next === -1 ? (
          step.done ? (
            <button type="button" className="button primary" onClick={() => onGo(-1)}>
              {t("setupGuide.finish")}
            </button>
          ) : null
        ) : (
          <button type="button" className={step.done ? "button primary" : "button"} onClick={() => onGo(next)}>
            {step.done ? t("setupGuide.continue") : t("setupGuide.skip")}
          </button>
        )}
      </div>
    </section>
  );
}

function StepBody({ id, done, onGo }: { id: StepId; done: boolean; onGo: (i: number) => void }) {
  switch (id) {
    case "project":
      return <ProjectStep done={done} />;
    case "repository":
      return <RepositoryStep onGo={onGo} />;
    case "runner":
      return <RunnerStep done={done} />;
    case "telegram":
      return <TelegramStep />;
  }
}

function ProjectStep({ done }: { done: boolean }) {
  const { t } = useTranslation();
  const projects = useProjects();
  if (!done) return <NewProjectForm onDone={() => undefined} />;
  return (
    <>
      <ul>
        {projects.data?.map((p) => (
          <li key={p.id}>
            <Link to={`/projects/${encodeURIComponent(p.id)}`}>{p.name}</Link>
          </li>
        ))}
      </ul>
      <p className="muted">{t("setupGuide.membersLater")}</p>
    </>
  );
}

function RepositoryStep({ onGo }: { onGo: (i: number) => void }) {
  const { t } = useTranslation();
  const projects = useProjects();
  const integrations = useIntegrations();
  const [chosen, setChosen] = useState<string>();
  if (projects.isPending || integrations.isPending) return <Loading />;
  if (projects.isError || integrations.isError) return null; // the page shows the error with a retry
  if (projects.data.length === 0) {
    return (
      <p>
        {t("setupGuide.projectFirst")}{" "}
        <button type="button" className="button subtle" onClick={() => onGo(0)}>
          {t("setupGuide.toProjectStep")}
        </button>
      </p>
    );
  }
  const github = integrations.data.github;
  const project = projects.data.find((p) => p.id === chosen) ?? projects.data[0]!;
  return (
    <>
      <h3>{t("setupGuide.githubApp")}</h3>
      {github ? (
        <>
          <GitHubAppStatus app={github} />
          <p>
            <Link to="/integrations">{t("setupGuide.manageIntegrations")}</Link>
          </p>
        </>
      ) : (
        <GitHubSettings app={null} />
      )}
      <h3>{t("setupGuide.repository")}</h3>
      <p className="muted">{t("github.guideRuleset")}</p>
      {projects.data.length > 1 && (
        <SelectField label={t("setupGuide.forProject")} value={project.id} onChange={(e) => setChosen(e.target.value)}>
          {projects.data.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </SelectField>
      )}
      <ProjectRepositories key={project.id} project={project} />
    </>
  );
}

function ProjectRepositories({ project }: { project: Project }) {
  const { t } = useTranslation();
  const data = useProjectIntegrations(project.id);
  if (data.isPending) return <Loading />;
  if (data.isError) return <ErrorState message={errorMessage(t, data.error)} onRetry={() => void data.refetch()} />;
  return (
    <>
      {data.data.repositories.length > 0 && <Repositories project={project} repositories={data.data.repositories} />}
      <AddRepository project={project} />
    </>
  );
}

function RunnerStep({ done }: { done: boolean }) {
  const { t, i18n } = useTranslation();
  const runners = useRunners(); // kept live by the page while this step is open
  const create = useCreateEnrollmentToken();
  const [shown, setShown] = useState<{ token: string; expiresAt: string } | null>(null);
  const [error, setError] = useState<string>();
  const list = runners.data ?? [];
  const approved = list.filter((r) => r.status === "approved");
  const pending = list.filter((r) => r.status === "pending");

  async function issue() {
    setError(undefined);
    try {
      const r = await create.mutateAsync();
      create.reset(); // drop the response (with the token) from the mutation cache
      setShown({ token: r.token, expiresAt: r.enrollmentToken.expiresAt });
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  const install = installRunnerCommand();
  const enroll = enrollCommand();
  return (
    <>
      {done && (
        <ul>
          {approved.map((r) => (
            <li key={r.id}>
              <Link to={`/runners/${encodeURIComponent(r.id)}`}>{r.hostname}</Link>
            </li>
          ))}
        </ul>
      )}
      {pending.map((r) => (
        <PendingRunner key={r.id} runner={r} />
      ))}
      {!done && pending.length === 0 && (
        <>
          <FormAlert message={error} />
          {shown ? (
            <div className="setup-secret">
              <p>{t("runners.tokenText", { date: formatDateTime(shown.expiresAt, i18n.language) })}</p>
              <p>
                <code className="secret-value link">{shown.token}</code>
              </p>
              <CopyButton text={shown.token} label={t("runners.copyToken")} failedHint={t("runners.copyFailed")} />
              <p>{t("setupGuide.runInstall")}</p>
              <pre className="command">
                <code>{install}</code>
              </pre>
              <CopyButton text={install} label={t("runners.copyCommand")} failedHint={t("runners.copyFailed")} />
              <p className="muted">
                {t("setupGuide.orEnroll")} <code>{enroll}</code>
              </p>
              {needsHttpsForRemote() && <p className="warning">{t("runners.httpsWarning")}</p>}
              <p className="setup-waiting" aria-live="polite">
                {t("setupGuide.waitingForRunner")}
              </p>
            </div>
          ) : (
            <button type="button" className="button primary" onClick={() => void issue()} disabled={create.isPending}>
              {create.isPending ? t("form.submitting") : t("setupGuide.createToken")}
            </button>
          )}
        </>
      )}
    </>
  );
}

/** A machine that enrolled and waits: compare the fingerprint, then approve it for projects. */
function PendingRunner({ runner }: { runner: Runner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = useRunnerAction(runner.id);
  return (
    <div className="setup-runner">
      <p>
        <strong>{t("setupGuide.runnerAppeared", { name: runner.hostname })}</strong>
      </p>
      <p>
        {t("setupGuide.compareFingerprint")} <code className="fingerprint">{runner.fingerprint}</code>
      </p>
      <ProjectsForm
        runner={runner}
        headingLevel={3}
        busy={action.isPending}
        onSubmit={async (projectIds) => {
          await action.mutateAsync({ kind: "approve", projectIds });
          notify(t("runners.approved", { name: runner.hostname }));
        }}
      />
    </div>
  );
}

function TelegramStep() {
  const { t } = useTranslation();
  const settings = useTelegramSettings();
  const guide = useSetupGuide(); // loaded by the page's progress already
  const miniAppUrl = guide.data ? miniAppAddress(guide.data.publicUrl) : null;
  return (
    <>
      {guide.data && !miniAppUrl && (
        <p className="warning" role="note">
          {t("setupGuide.telegramHttps")}
        </p>
      )}
      <h3>{t("setupGuide.botTitle")}</h3>
      {miniAppUrl && (
        <>
          <p>
            {t("setupGuide.miniAppUrl")} <code>{miniAppUrl}</code>
          </p>
          <CopyButton text={miniAppUrl} label={t("setupGuide.copyMiniAppUrl")} failedHint={t("runners.copyFailed")} />
        </>
      )}
      {settings.isPending && <Loading />}
      {settings.data && <TelegramSettingsForm loaded={settings.data} />}
      {settings.data?.configured && <TelegramLinkSection />}
    </>
  );
}

function AllSet({ focus }: { focus: boolean }) {
  const { t } = useTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);
  return (
    <section className="card setup-panel setup-success" aria-labelledby="setup-all-set">
      <h2 id="setup-all-set" ref={heading} tabIndex={-1}>
        {t("setupGuide.allSetTitle")}
      </h2>
      <p>{t("setupGuide.allSetText")}</p>
      <Link className="button primary" to="/tasks">
        {t("setupGuide.toTasks")}
      </Link>
    </section>
  );
}

/** Hides the Overview banner for the whole installation; the guide stays reachable at /setup. */
function DismissGuide() {
  const { t } = useTranslation();
  const dismiss = useDismissSetupGuide();
  const navigate = useNavigate();
  const notify = useNotify();
  const [error, setError] = useState<string>();
  return (
    <div className="setup-dismiss">
      <FormAlert message={error} />
      <button
        type="button"
        className="button subtle"
        disabled={dismiss.isPending}
        onClick={() => {
          setError(undefined);
          dismiss.mutate(undefined, {
            onSuccess: () => {
              notify(t("setupGuide.dismissed"));
              navigate("/");
            },
            onError: (err) => setError(errorMessage(t, err)),
          });
        }}
      >
        {t("setupGuide.dismiss")}
      </button>
      <p className="muted">{t("setupGuide.dismissHint")}</p>
    </div>
  );
}
