import type { TFunction } from "i18next";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { GitHubApp, GitHubCandidate, LosingRepository } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { Disclosure } from "../../ui/Disclosure";
import { errorMessage } from "../../ui/errors";
import { ExternalLink } from "../../ui/ExternalLink";
import { FormAlert } from "../../ui/feedback";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useGitHubCandidate } from "./api";
import { installURL, useRecheckOnReturn } from "./GitHubConnect";
import { githubFailure } from "./GitHubSettings";

const SHOWN = 8;

const Repositories = ({ list }: { list: LosingRepository[] }) => {
  const { t } = useTranslation();
  return (
    <ul className="plain-list github-repos">
      {list.map((r) => (
        <li key={r.fullName}>
          {r.project ? t("githubCandidate.repository", { repository: r.fullName, project: r.project }) : r.fullName}
          {r.new && (
            <>
              {" "}
              <Badge tone="warning">{t("githubCandidate.new")}</Badge>
            </>
          )}
        </li>
      ))}
    </ul>
  );
};

/** The repositories that lose access, under what each of them loses. */
function Losses({ losing }: { losing: LosingRepository[] }) {
  const { t } = useTranslation();
  const groups = new Map<string, LosingRepository[]>();
  for (const r of losing) {
    const why = t(`githubCandidate.loss_${r.reason}`, { permissions: (r.missing ?? []).map((p) => t(`githubConnect.perm_${p}`)).join(", ") });
    groups.set(why, [...(groups.get(why) ?? []), r]);
  }
  return (
    <div className="losses">
      {[...groups].map(([why, list]) => (
        <div key={why}>
          <p>
            <strong>{why}</strong>
          </p>
          <Repositories list={list.slice(0, SHOWN)} />
          {list.length > SHOWN && (
            <Disclosure title={t("githubConnect.repositoriesMore", { count: list.length - SHOWN })}>
              <Repositories list={list.slice(SHOWN)} />
            </Disclosure>
          )}
        </div>
      ))}
    </div>
  );
}

function refusal(t: TFunction, c: GitHubCandidate): string {
  if (c.check.code === "timeout") return t("githubCandidate.timeout");
  if (c.check.code === "expired") return t("githubCandidate.expired", { id: c.appId });
  return githubFailure(t, c.check);
}

/** KIN-613: a new App or key that is not in use: under test, refused, or waiting because repositories would lose access. */
export function GitHubCandidateNotice({ app }: { app: GitHubApp }) {
  const { t } = useTranslation();
  const c = app.candidate;
  const values = { id: c?.appId ?? 0, current: app.appId };
  return (
    <>
      {/* The live region is always there, so its text is announced when it appears. */}
      <div aria-live="polite">
        {c?.state === "testing" && !c.waitsUntil && (
          <p className="check-result">
            {t(c.appId === app.appId ? "githubCandidate.testingKey" : "githubCandidate.testingApp", values)}
            {c.webhookSecret && <> {t("githubCandidate.testingWebhook")}</>}
          </p>
        )}
        {c?.state === "refused" && (
          <Card tone="warn" title={t("integrations.candidateFailedTitle")} headingLevel={3} className="github-candidate">
            <p>{refusal(t, c)}</p>
            <p>{t(c.appId === app.appId ? "githubCandidate.refusedKey" : "githubCandidate.refusedApp", values)}</p>
          </Card>
        )}
      </div>
      {c?.waitsUntil && <Waiting app={app} candidate={c} until={c.waitsUntil} />}
    </>
  );
}

function Waiting({ app, candidate: c, until }: { app: GitHubApp; candidate: GitHubCandidate; until: string }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const check = useGitHubCandidate("check");
  const use = useGitHubCandidate("use");
  const discard = useGitHubCandidate("discard");
  const [ask, setAsk] = useState<"use" | "discard">();
  const close = () => setAsk(undefined);
  const busy = check.isPending || c.state === "testing";
  useRecheckOnReturn(!busy && !ask, () => check.mutate(c));
  const install = installURL(c);
  const failed = check.error ?? use.error ?? discard.error;
  const values = { id: c.appId, current: app.appId, count: c.losing.length };
  return (
    <Card tone="warn" title={t("githubCandidate.waitingTitle", values)} headingLevel={3} className="github-candidate github-notice">
      <FormAlert message={failed ? (isApiError(failed, "candidate_changed") ? t("githubCandidate.changed") : errorMessage(t, failed)) : undefined} />
      <div aria-live="polite">
        <p>{c.switching ? t("githubCandidate.switching", values) : c.changed ? t("githubCandidate.grew", values) : t("githubCandidate.waitingText", values)}</p>
      </div>
      <Losses losing={c.losing} />
      {c.check.status === "failed" && <p>{t("githubCandidate.lastTest", { reason: githubFailure(t, c.check) })}</p>}
      <p>{t("githubCandidate.waitingNext", { ...values, date: formatDateTime(until, i18n.language) })}</p>
      <div className="form-actions">
        {install && (
          <ExternalLink className={buttonClass("primary")} href={install}>
            {t("githubCandidate.openOnGitHub")}
          </ExternalLink>
        )}
        <Button loading={busy} loadingText={t("githubConnect.checking")} onClick={() => check.mutate(c)}>
          {t("githubConnect.checkAgain")}
        </Button>
        <Button disabled={busy} onClick={() => setAsk("use")}>
          {t("githubCandidate.use")}
        </Button>
        <Button variant="ghost" disabled={busy} onClick={() => setAsk("discard")}>
          {t("githubCandidate.discard")}
        </Button>
      </div>
      {ask === "use" && (
        <ConfirmDialog
          title={t("githubCandidate.useTitle", values)}
          text={t("githubCandidate.useText", values)}
          confirmLabel={t("githubCandidate.use")}
          cancelLabel={t("users.cancel")}
          busy={use.isPending}
          onConfirm={() => use.mutate(c, { onSettled: close })}
          onCancel={close}
        >
          <Losses losing={c.losing} />
        </ConfirmDialog>
      )}
      {ask === "discard" && (
        <ConfirmDialog
          title={t("githubCandidate.discardTitle", values)}
          text={t("githubCandidate.discardText", values)}
          confirmLabel={t("githubCandidate.discard")}
          cancelLabel={t("users.cancel")}
          busy={discard.isPending}
          onConfirm={() => discard.mutate(c, { onSuccess: () => notify(t("githubCandidate.discarded")), onSettled: close })}
          onCancel={close}
        />
      )}
    </Card>
  );
}
