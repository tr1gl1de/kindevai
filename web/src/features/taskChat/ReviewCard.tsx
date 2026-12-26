import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { DecisionShell } from "../../ui/DecisionCard";
import { ExternalLink } from "../../ui/ExternalLink";
import { TextAreaField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import type { ReviewCardData } from "../../api/types";
import { ALREADY_SENT } from "./reviewApi";
import { reviewFailure } from "./reviewFailure";
import "./reviewCard.css";

const MAX_COMMENT = 4000;
const MAX_CI_LINE = 160;
// A badge only for a CI that failed or still runs (the tones of the pull request's own badge, tasks/workBadges, KIN-583);
// a passed or waived one is plain words (calm-ui).

export interface ReviewCardProps {
  card: ReviewCardData;
  /** Approve the merge into dev (the existing approval). */
  onMerge: () => Promise<unknown>;
  /** Send the pull request back with the Owner's comment. */
  onRework: (comment: string) => Promise<unknown>;
  busy?: "merge" | "rework" | null;
  error?: unknown;
  /** The card's heading level: 2 where it stands under the page's title. */
  level?: 2 | 3;
  /** The rework comment, when it is kept outside the card (KIN-583): the card may go away under the writer. */
  draft?: string;
  onDraft?: (text: string) => void;
  /** Said over the comment field: that it was restored, or is not kept (KIN-609). */
  notice?: ReactNode;
}

/**
 * KIN-516: the pull request into dev waits for the Owner. The card is the whole decision, in the shell every
 * decision wears (KIN-617), on the task's page; the task's chat has a line that leads to it (KIN-435). It says what changed,
 * whether CI and the independent reviewer agree, then Merge or Rework. One button is primary, following what the server takes now: while CI is red or running Merge is
 * `aria-disabled` with the reason beside it (it keeps the focus) and Rework still works; with red CI Rework leads.
 */
export function ReviewCard({ card, onMerge, onRework, busy = null, error, level = 3, draft, onDraft, notice }: ReviewCardProps) {
  const { t } = useTranslation();
  const id = useId();
  // A kept text comes back with its form open, without taking the focus: that is for a form the reader opens.
  const [asking, setAsking] = useState(() => !!draft);
  // It may arrive a render later (who reads is not known at once, KIN-609).
  const [came, setCame] = useState(() => !!draft);
  if (!came && draft) {
    setCame(true);
    setAsking(true);
  }
  const [own, setOwn] = useState("");
  const comment = draft ?? own;
  const setComment = onDraft ?? setOwn;
  const opened = useRef(false);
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
    if (asking && opened.current) area.current?.focus();
  }, [asking]);
  const waiting = card.ci === "failed" || card.ci === "pending";
  const left = card.reworkLimit - card.reworkRound;
  const exhausted = left <= 0;
  const files = card.pulls.reduce((n, p) => n + Math.max(p.filesTotal, p.files.length), 0);
  // With red CI and no rounds left both buttons are closed: one sentence says what is left to do.
  const stuck = card.ci === "failed" && exhausted;
  const reason = stuck ? t("reviewCard.stuck", { limit: card.reworkLimit })
    : card.ci === "failed" ? t("reviewCard.wait_failed") : t("reviewCard.wait_pending");
  const fail = error ? reviewFailure(t, error) : undefined;
  const held = !!busy || merged;
  const rework = card.ci === "failed" && !exhausted;
  const sensitive = new Set(card.sensitivePaths);
  // Named in the list where they are in it; only the others need a line of their own (KIN-617).
  const elsewhere = (card.sensitivePaths ?? []).filter((f) => !card.pulls.some((p) => p.files.includes(f)));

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
    <DecisionShell state="open" heading={t("reviewCard.title")} headingId={`${id}-h`} level={level}
      badge={card.ci === "failed" || card.ci === "pending" ? <Badge tone={card.ci === "failed" ? "danger" : "info"}>{t(`reviewCard.ci_${card.ci}`)}</Badge>
        : <span className="muted small">{t(`reviewCard.ci_${card.ci}`)}</span>}>
      <div className="review-card-body">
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
            {p.files.length > 0 && <Files pull={p} sensitive={sensitive} />}
            {p.ci === "failed" && p.ciDetail && <CiDetail text={p.ciDetail} />}
          </li>
        ))}
      </ul>
      <p className="row review-card-reviewer">
        {card.reviewer ? (
          <>
            {card.reviewer.verdict === "approve" ? <span>{t("reviewCard.verdict_approve")}</span>
              : <Badge tone="warning">{t(`reviewCard.verdict_${card.reviewer.verdict}`)}</Badge>}{" "}
            {card.reviewer.findings > 0 && <span>{t("reviewCard.findings", { count: card.reviewer.findings })}</span>}
            {card.reviewer.summary && <span className="review-card-summary">{card.reviewer.summary}</span>}
          </>
        ) : (
          <span className="muted">{t("reviewCard.noVerdict")}</span>
        )}
      </p>
      {elsewhere.length > 0 && (
        <p className="small review-card-risk">{t("reviewCard.sensitive", { count: elsewhere.length, paths: elsewhere.join(", ") })}</p>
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
            aria-disabled={exhausted || held || undefined} aria-describedby={stuck ? `${id}-why` : exhausted ? `${id}-spent` : undefined}
            onClick={() => {
              if (!exhausted && !held) {
                opened.current = true;
                setAsking(true);
              }
            }}>
            {t("reviewCard.rework")}
          </Button>
          {waiting && <p id={`${id}-why`} className="muted small review-card-why">{reason}</p>}
          {exhausted && !stuck && <p id={`${id}-spent`} className="muted small review-card-why">{t("reviewCard.spent", { limit: card.reworkLimit })}</p>}
        </div>
      ) : (
        <p className="muted small">{t("reviewCard.ownerOnly")}</p>
      )}
      {asking && card.canDecide && (
        <form id={`${id}-form`} className="review-card-form" onSubmit={(e) => void send(e)}>
          {notice}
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
      </div>
    </DecisionShell>
  );
}

const SHOWN_FILES = 8;
/** The changed files, each once: the sensitive ones first, marked in words, and never among those left out. */
function Files({ pull, sensitive }: { pull: ReviewCardData["pulls"][number]; sensitive: ReadonlySet<string> }) {
  const { t } = useTranslation();
  const marked = pull.files.filter((f) => sensitive.has(f));
  const shown = [...marked, ...pull.files.filter((f) => !sensitive.has(f)).slice(0, Math.max(0, SHOWN_FILES - marked.length))];
  const more = Math.max(pull.filesTotal, pull.files.length) - shown.length; // the server lists only so many
  return (
    <ul className="review-card-files plain-list" aria-label={t("reviewCard.filesOf", { repository: pull.repository })}>
      {shown.map((f) => <li key={f}><code>{f}</code>{sensitive.has(f) && <> <Badge tone="warning">{t("reviewCard.sensitiveMark")}</Badge></>}</li>)}
      {more > 0 && <li className="muted">{t("reviewCard.more", { count: more })}</li>}
    </ul>
  );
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
