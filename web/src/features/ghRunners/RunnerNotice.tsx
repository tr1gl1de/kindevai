import { useTranslation } from "react-i18next";
import type { GHRunner } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { Skeleton } from "../../ui/Skeleton";
import { useResourcePolicy } from "./api";
import { reasonCode } from "./model";
import { ReasonLabel, reasonTexts, shownReason, suspendedAccount } from "./parts";

/**
 * KIN-623: why the runner does not run and what brings it back, said once. With several reasons the one a person can act
 * on leads (the suspended GitHub App, KIN-619: only its account's owner lifts it) and the machine's reason follows in
 * short, with nothing of it left out.
 */
export function RunnerNotice({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const reason = shownReason(r);
  const policy = useResourcePolicy(r.nodeId, !!reasonCode(reason));
  const texts = reasonTexts(t, i18n.language, reason, policy.data?.policy);
  const suspended = r.installationSuspended;
  if (!suspended && !texts) return null;
  const waiting = !!texts && policy.isPending;
  const detail = r.reasonDetail && <p className="muted">{t("ghRunners.reasonDetail", { detail: r.reasonDetail })}</p>;
  const tone = r.actual === "failed" || r.actual === "offline" ? "danger" : reason === "manual" ? "neutral" : "warning";
  const badge = texts && (
    <Badge tone={tone}>
      <ReasonLabel reason={reason} />
    </Badge>
  );
  return (
    <Card
      title={t(suspended ? "ghRunners.suspendedTitle" : "ghRunners.reasonTitle")}
      tone={!suspended && reason === "manual" ? undefined : "warn"}
      className="page-section gh-notice"
    >
      {suspended ? (
        <>
          <p>{t("ghRunners.suspendedWhy", { account: suspendedAccount(r) })}</p>
          <h3 className="heading-text gh-resume-title">{t("ghRunners.howToResume")}</h3>
          <p>{t("ghRunners.suspendedResume", { account: suspendedAccount(r) })}</p>
          {texts && (
            <div className="gh-notice-also">
              <p>
                <span className="gh-notice-label">{t("ghRunners.noticeAlso")}</span> {badge}
              </p>
              {waiting ? <Skeleton lines={2} /> : <p>{[texts.why, texts.resume].filter(Boolean).join(" ")}</p>}
              {detail}
            </div>
          )}
        </>
      ) : (
        texts && (
          <>
            <p className="gh-reason-label">{badge}</p>
            {waiting ? (
              <Skeleton lines={2} />
            ) : (
              <>
                {texts.why && <p>{texts.why}</p>}
                <h3 className="heading-text gh-resume-title">{t("ghRunners.howToResume")}</h3>
                <p>{texts.resume}</p>
              </>
            )}
            {detail}
          </>
        )
      )}
    </Card>
  );
}
