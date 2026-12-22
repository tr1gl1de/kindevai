import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { ExternalLink } from "../../ui/ExternalLink";
import { TextAreaField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import type { ReviewCardData } from "../../api/types";
import { ALREADY_SENT } from "./reviewApi";
import "./reviewCard.css";

const MAX_COMMENT = 4000;
const MAX_CI_LINE = 160;
const CI_TONE: Record<ReviewCardData["ci"], Tone> = { passed: "success", failed: "danger", pending: "warning" };

export interface ReviewCardProps {
  card: ReviewCardData;
  /** Approve the merge into dev (the existing approval). */
  onMerge: () => Promise<unknown>;
  /** Send the pull request back with the Owner's comment. */
  onRework: (comment: string) => Promise<unknown>;
  busy?: "merge" | "rework" | null;
  error?: unknown;
  /** The card's heading level: 3 in the chat, 2 where it stands under the page's title. */
  level?: 2 | 3;
}

/**
 * KIN-516: the pull request into dev waits for the Owner. The card is the whole decision in the chat: what changed,
 * whether CI and the independent reviewer agree, then Merge or Rework. It is the same card in the chat and on the task
 * page (KIN-583). One button is primary, following what the server takes now: while CI is red or running Merge is
 * `aria-disabled` with the reason beside it (it keeps the focus) and Rework still works; with red CI Rework leads.
 */
export function ReviewCard({ card, onMerge, onRework, busy = null, error, level = 3 }: ReviewCardProps) {
  const { t } = useTranslation();
  const id = useId();
  const [asking, setAsking] = useState(false);
  const [comment, setComment] = useState("");
  const [said, setSaid] = useState("");
  // The merge that went through holds the buttons until the card is read again; the ref stops the second tap of a double
  // one before React shows the first as running.
  const [mergedAs, setMergedAs] = useState("");
  const sending = useRef(false);
  const shownAs = `${card.approvalId}:${card.fingerprint}`;
  const merged = mergedAs === shownAs;
  const reworkBtn = useRef<HTMLButtonElement>(null);
  const area = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (asking) area.current?.focus();
  }, [asking]);
  const waiting = card.ci !== "passed";
  const left = card.reworkLimit - card.reworkRound;
  const exhausted = left <= 0;
  const files = card.pulls.reduce((n, p) => n + Math.max(p.filesTotal, p.files.length), 0);
  const reason = card.ci === "failed" ? t("reviewCard.wait_failed") : t("reviewCard.wait_pending");
  const fail = error ? reviewFailure(t, error) : undefined;
  const held = !!busy || merged;
  const rework = card.ci === "failed" && !exhausted;
  const Heading: "h2" | "h3" = `h${level}`;

  const merge = async () => {
    if (waiting || held || sending.current) return;
    sending.current = true;
    try {
      await onMerge();
      setMergedAs(shownAs);
      setSaid(t("reviewCard.merged"));
    } catch {
      /* shown by `error` */
    } finally {
      sending.current = false;
    }
  };
  const send = async (e: FormEvent) => {
    e.preventDefault();
    const text = comment.trim();
    if (!text || held || sending.current) return;
    sending.current = true;
    try {
      const sent = await onRework(text);
      setSaid(t(sent === ALREADY_SENT ? "reviewCard.alreadySent" : "reviewCard.reworked"));
      setAsking(false);
      setComment("");
    } catch {
      /* shown by `error` */
    } finally {
      sending.current = false;
    }
  };

  return (
    <section className="review-card" aria-labelledby={`${id}-h`}>
      <header className="review-card-head">
        <Heading id={`${id}-h`} className="review-card-title">{t("reviewCard.title")}</Heading>
        <Badge tone={CI_TONE[card.ci]}>{t(`reviewCard.ci_${card.ci}`)}</Badge>
      </header>
      <ul className="review-card-pulls plain-list">
        {card.pulls.map((p) => (
          <li key={`${p.repository}#${p.number}`} className="review-card-pull">
            <p className="review-card-pr">
              {p.url ? <ExternalLink href={p.url}>{t("reviewCard.pr", { repository: p.repository, number: p.number })}</ExternalLink>
                : t("reviewCard.pr", { repository: p.repository, number: p.number })}
              {p.base && <span className="muted"> {t("reviewCard.into", { base: p.base })}</span>}
            </p>
            <p className="muted small">
              {t("reviewCard.files", { count: Math.max(p.filesTotal, p.files.length) })}
              {p.additions !== undefined && p.deletions !== undefined && (
                <> <span className="review-card-add">+{p.additions}</span> <span className="review-card-del">−{p.deletions}</span></>
              )}
            </p>
            {p.files.length > 0 && (
              <ul className="review-card-files plain-list" aria-label={t("reviewCard.filesOf", { repository: p.repository })}>
                {p.files.slice(0, 8).map((f) => <li key={f}><code>{f}</code></li>)}
                {p.files.length > 8 && <li className="muted">{t("reviewCard.more", { count: p.files.length - 8 })}</li>}
              </ul>
            )}
            {p.ci === "failed" && p.ciDetail && <CiDetail text={p.ciDetail} />}
          </li>
        ))}
      </ul>
      <p className="review-card-reviewer">
        {card.reviewer ? (
          <>
            <Badge tone={card.reviewer.verdict === "approve" ? "success" : "warning"}>{t(`reviewCard.verdict_${card.reviewer.verdict}`)}</Badge>{" "}
            {t("reviewCard.findings", { count: card.reviewer.findings })}
            {card.reviewer.summary && <span className="review-card-summary">{card.reviewer.summary}</span>}
          </>
        ) : (
          <span className="muted">{t("reviewCard.noVerdict")}</span>
        )}
      </p>
      {!!card.sensitivePaths?.length && (
        <p className="small review-card-risk">{t("reviewCard.sensitive", { count: card.sensitivePaths.length, paths: card.sensitivePaths.join(", ") })}</p>
      )}
      {!!card.outsidePlan?.length && (
        <p className="small review-card-risk">{t("reviewCard.outside", { count: card.outsidePlan.length, paths: card.outsidePlan.join(", ") })}</p>
      )}
      {card.pulls.length > 1 && <p className="muted small">{t("reviewCard.summary", { files, count: card.pulls.length })}</p>}
      {card.canDecide ? (
        <div className="row review-card-actions">
          <Button variant={rework || asking ? "secondary" : "primary"} loading={busy === "merge"} loadingText={t("reviewCard.merging")}
            aria-disabled={waiting || held || undefined} aria-describedby={waiting ? `${id}-why` : undefined} onClick={() => void merge()}>
            {t("reviewCard.merge")}
          </Button>
          <Button ref={reworkBtn} variant={rework && !asking ? "primary" : "secondary"} aria-expanded={asking} aria-controls={`${id}-form`}
            aria-disabled={exhausted || held || undefined} aria-describedby={exhausted ? `${id}-spent` : undefined}
            onClick={() => {
              if (!exhausted && !held) setAsking(true);
            }}>
            {t("reviewCard.rework")}
          </Button>
          {waiting && <p id={`${id}-why`} className="muted small review-card-why">{reason}</p>}
          {exhausted && <p id={`${id}-spent`} className="muted small review-card-why">{t("reviewCard.spent", { limit: card.reworkLimit })}</p>}
        </div>
      ) : (
        <p className="muted small">{t("reviewCard.ownerOnly")}</p>
      )}
      {asking && card.canDecide && (
        <form id={`${id}-form`} className="review-card-form" onSubmit={(e) => void send(e)}>
          <TextAreaField label={t("reviewCard.commentLabel")} hint={t("reviewCard.commentHint", { left })} rows={3} maxLength={MAX_COMMENT}
            ref={area} required value={comment} onChange={(e) => setComment(e.target.value)} measure="full"
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setAsking(false);
                reworkBtn.current?.focus();
              }
            }} />
          <div className="row review-card-actions">
            <Button type="submit" variant="primary" loading={busy === "rework"} loadingText={t("reviewCard.sending")}
              disabled={!comment.trim()}>
              {t("reviewCard.send")}
            </Button>
            <Button variant="ghost" onClick={() => {
              setAsking(false);
              reworkBtn.current?.focus();
            }}>{t("reviewCard.cancel")}</Button>
          </div>
        </form>
      )}
      <FormAlert message={fail} />
      <output className="visually-hidden">{busy ? t("reviewCard.working") : said}</output>
    </section>
  );
}

/** What a refused or lost decision means and what to do next (KIN-583). The server's own sentence is not shown. */
function reviewFailure(t: TFunction, error: unknown): string {
  // KIN-528: the typed reason of a merge GitHub refused is worded here, once the server sends one.
  switch (isApiError(error) ? error.code : "") {
    case "stale_revision": return t("reviewCard.err_stale_revision");
    case "already_decided": return t("reviewCard.err_already_decided");
    case "not_ready": return t("reviewCard.err_not_ready");
    case "rework_exhausted": return t("reviewCard.err_rework_exhausted");
    case "forbidden": return t("reviewCard.err_forbidden");
    case "step_up_required": return errorMessage(t, error);
    default: return t("reviewCard.err_other", { error: errorMessage(t, error) });
  }
}

/** What CI said, untrusted: one short line of plain text, the whole of it folded. */
function CiDetail({ text }: { text: string }) {
  const line = text.split("\n", 1)[0] ?? "";
  const short = line.length > MAX_CI_LINE ? `${line.slice(0, MAX_CI_LINE)}…` : line;
  return (
    <>
      <p className="small review-card-ci-detail">{short}</p>
      {short !== text && <TechnicalDetails>{text}</TechnicalDetails>}
    </>
  );
}
