import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Badge, type Tone } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { ExternalLink } from "../../ui/ExternalLink";
import { TextAreaField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import type { ReviewCardData } from "../../api/types";
import { ALREADY_SENT } from "./reviewApi";
import "./reviewCard.css";

const MAX_COMMENT = 4000;
const CI_TONE: Record<ReviewCardData["ci"], Tone> = { passed: "success", failed: "danger", pending: "warning" };

export interface ReviewCardProps {
  card: ReviewCardData;
  /** Approve the merge into dev (the existing approval). */
  onMerge: () => Promise<unknown>;
  /** Send the pull request back with the Owner's comment. */
  onRework: (comment: string) => Promise<unknown>;
  busy?: "merge" | "rework" | null;
  error?: unknown;
}

/**
 * KIN-516: the pull request into dev waits for the Owner. The card is the whole decision in the chat: what changed,
 * whether CI and the independent reviewer agree, then Merge or Rework. While CI is red or running both are
 * `aria-disabled` with the reason beside them (they keep the focus); questions go to the agent in the composer below.
 */
export function ReviewCard({ card, onMerge, onRework, busy = null, error }: ReviewCardProps) {
  const { t } = useTranslation();
  const id = useId();
  const [asking, setAsking] = useState(false);
  const [comment, setComment] = useState("");
  const [said, setSaid] = useState("");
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
  const fail = error ? errorMessage(t, error) : undefined;

  const merge = async () => {
    if (waiting || busy) return;
    try {
      await onMerge();
      setSaid(t("reviewCard.merged"));
    } catch {
      /* shown by `error` */
    }
  };
  const send = async (e: FormEvent) => {
    e.preventDefault();
    const text = comment.trim();
    if (!text || busy) return;
    try {
      const sent = await onRework(text);
      setSaid(t(sent === ALREADY_SENT ? "reviewCard.alreadySent" : "reviewCard.reworked"));
      setAsking(false);
      setComment("");
    } catch {
      /* shown by `error` */
    }
  };

  return (
    <section className="review-card" aria-labelledby={`${id}-h`}>
      <header className="review-card-head">
        <h3 id={`${id}-h`} className="review-card-title">{t("reviewCard.title")}</h3>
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
            {p.ci === "failed" && p.ciDetail && <p className="small review-card-ci-detail">{p.ciDetail}</p>}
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
      <p className="muted small">{t("reviewCard.summary", { files, count: card.pulls.length })}</p>
      {card.canDecide ? (
        <div className="row review-card-actions">
          <Button variant="primary" loading={busy === "merge"} loadingText={t("reviewCard.merging")}
            aria-disabled={waiting || !!busy || undefined} aria-describedby={waiting ? `${id}-why` : undefined} onClick={() => void merge()}>
            {t("reviewCard.merge")}
          </Button>
          <Button ref={reworkBtn} variant="secondary" aria-expanded={asking} aria-controls={`${id}-form`}
            aria-disabled={waiting || exhausted || !!busy || undefined} aria-describedby={waiting ? `${id}-why` : exhausted ? `${id}-spent` : undefined}
            onClick={() => {
              if (!waiting && !exhausted && !busy) setAsking(true);
            }}>
            {t("reviewCard.rework")}
          </Button>
          {waiting && <p id={`${id}-why`} className="muted small review-card-why">{reason}</p>}
          {!waiting && exhausted && <p id={`${id}-spent`} className="muted small review-card-why">{t("reviewCard.spent", { limit: card.reworkLimit })}</p>}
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
            <Button type="submit" variant="secondary" loading={busy === "rework"} loadingText={t("reviewCard.sending")}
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
