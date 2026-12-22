import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import { buttonClass } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { ErrorState, Loading, PageHeading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useProjects } from "../projects/api";
import { useSetupGuide } from "../setup/guide";
import { useTelegramSettings } from "../telegram/queries";
import { useGitHubManifest, useIntegrations } from "./api";
import { GitHubCallbackPage } from "./GitHubCallbackPage";
import { GitHubCard } from "./GitHubCard";
import { useIntakeSettings } from "./intakeApi";
import { SystemCard } from "./SystemCard";
import { YouTrackCard } from "./YouTrackCard";

/**
 * Both pages of /integrations: the settings, and where GitHub sends the Owner back to (KIN-280). One entry keeps the
 * first visit's JavaScript within its budget: a lazy page of its own would add its chunk to the route table.
 */
export function IntegrationsPage() {
  return useLocation().pathname.endsWith("/github/callback") ? <GitHubCallbackPage /> : <Settings />;
}

/** Owner-only: a card per connected system (KIN-279) and where projects are linked to them. */
function Settings() {
  const { t } = useTranslation();
  const integrations = useIntegrations();
  const read = useShownData(integrations);
  const failed = integrations.isError && !read;
  const { hash } = useLocation();
  const loading = useFirstLoad(
    integrations,
    useGitHubManifest(),
    useIntakeSettings(!!integrations.data?.youtrack),
    useProjects(),
    useTelegramSettings(),
    useSetupGuide(),
  );
  const loaded = integrations.isSuccess && !loading;
  useEffect(() => {
    // Back from GitHub (KIN-280): its card may be below the fold.
    if (loaded && hash === "#github-title") document.getElementById("github-title")?.scrollIntoView?.();
  }, [hash, loaded]);
  return (
    <>
      <PageHeading>{t("integrations.title")}</PageHeading>
      <p className="muted">{t("integrations.intro")}</p>
      {integrations.isPending || loading ? (
        <Loading />
      ) : (
        <>
          <div className="systems">
            {failed || !read ? (
              <ErrorState message={errorMessage(t, integrations.error)} onRetry={() => void integrations.refetch()} />
            ) : (
              <>
                <GitHubCard app={read.github ?? null} />
                <YouTrackCard connection={read.youtrack} />
              </>
            )}
            <TelegramCard />
          </div>
          <ProjectLinks />
        </>
      )}
    </>
  );
}

/** The bot has a page of its own; here only its state. Nothing tests its token, so it is never "connected". */
function TelegramCard() {
  const { t } = useTranslation();
  const bot = useTelegramSettings();
  const state = useShownData(bot);
  return (
    <SystemCard
      title="Telegram"
      about={t("integrations.telegramAbout")}
      status={state ? (state.configured ? "configured" : "missing") : "unknown"}
      actions={
        <Link className={buttonClass("secondary", "sm")} to="/settings/telegram" aria-label={t("integrations.setUpNamed", { name: "Telegram" })}>
          {t("integrations.setUp")}
        </Link>
      }
    >
      {state?.configured && state.botUsername && <p className="system-address">@{state.botUsername}</p>}
      {bot.isError && !state && <ErrorState message={errorMessage(t, bot.error)} onRetry={() => void bot.refetch()} />}
    </SystemCard>
  );
}

/** Project bindings live on each project's page; list the projects to get there. */
function ProjectLinks() {
  const { t } = useTranslation();
  const projects = useProjects();
  const list = useShownData(projects);
  return (
    <Section title={t("integrations.projectsTitle")} description={t("integrations.projectsHint")}>
      {projects.isPending && <Loading />}
      {projects.isError && !list && <ErrorState message={errorMessage(t, projects.error)} onRetry={() => void projects.refetch()} />}
      {list?.length === 0 && (
        <p>
          <Link to="/projects">{t("integrations.noProjects")}</Link>
        </p>
      )}
      {list && list.length > 0 && (
        <ul className="link-list project-links">
          {list.map((p) => (
            <li key={p.id}>
              <Link className="tap-link" to={`/projects/${encodeURIComponent(p.id)}/repositories`}>
                {p.name}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}
