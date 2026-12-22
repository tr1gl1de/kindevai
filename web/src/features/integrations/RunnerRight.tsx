import { useTranslation } from "react-i18next";
import type { GitHubApp, GitHubInstallation } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { errorMessage, useShownData } from "../../ui/errors";
import { ExternalLink } from "../../ui/ExternalLink";
import { FormAlert } from "../../ui/feedback";
import { useCheckGitHub, useIntegrations } from "./api";
import { appPermissionsURL } from "./appPermissionsURL";
import "./integrations.css";

/** Where runners cannot be registered: the account has not granted Administration. A suspended one gives nothing at all. */
export const withoutRunners = (app: GitHubApp | null | undefined): GitHubInstallation[] => (app?.installations ?? []).filter((i) => !i.runners && !i.suspended);

/** How the Owner grants the permission that only GitHub runners need: both steps are GitHub's, Kindevai cannot do them. */
export function RunnerRightSteps({ app }: { app: GitHubApp }) {
  const { t } = useTranslation();
  const check = useCheckGitHub();
  const url = appPermissionsURL(app);
  return (
    <>
      <ol className="runner-right-steps">
        <li>
          {t("githubConnect.runnersStepAdd")}{" "}
          <ExternalLink className="tap-link" href={url ?? "https://github.com/settings/apps"}>
            {t(url ? "githubConnect.runnersOpenApp" : "githubConnect.runnersOpenApps")}
          </ExternalLink>
        </li>
        <li>
          {t("githubConnect.runnersStepApprove")}
          {withoutRunners(app).map((i) => i.url && (
            <span key={i.account}>
              {" "}
              <ExternalLink className="tap-link" href={i.url}>
                {t("githubConnect.runnersOpenInstallation", { account: i.account })}
              </ExternalLink>
            </span>
          ))}
        </li>
        <li>{t("githubConnect.runnersStepCheck")}</li>
      </ol>
      <FormAlert message={check.error ? errorMessage(t, check.error) : undefined} />
      <div className="form-actions">
        <Button loading={check.isPending || app.check.status === "pending"} loadingText={t("githubConnect.checking")} onClick={() => check.mutate()}>
          {t("githubConnect.checkAgain")}
        </Button>
      </div>
    </>
  );
}

/** On the pages of GitHub runners (KIN-589): says in words that the App lacks the permission and what to do; else nothing. */
export function MissingRunnerRight() {
  const { t } = useTranslation();
  const app = useShownData(useIntegrations())?.github;
  const missing = withoutRunners(app);
  if (!app || missing.length === 0) return null;
  return (
    <Card tone="warn" title={t("githubConnect.runnersMissingTitle")} className="runner-right">
      <p>{t("githubConnect.runnersMissingText", { accounts: missing.map((i) => i.account).join(", ") })}</p>
      <RunnerRightSteps app={app} />
    </Card>
  );
}
