import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { DiscussionLimits } from "../../api/types";
import { Section } from "../../ui/Card";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { numberFormat } from "../../ui/intl";
import { Slider } from "../../ui/Slider";
import { useSaveQueue } from "../../ui/useSaveQueue";
import { useDiscussionLimits, useSaveDiscussionLimits } from "./api";
import { LIMIT_KEYS, LIMIT_RANGES, type LimitKey } from "./limits";
import "./planDiscussion.css";

/** The server names the timeout field answerTimeout. */
const serverField = (f: string | undefined): LimitKey | undefined =>
  f === "answerTimeout" ? "answerTimeoutMin" : LIMIT_KEYS.find((k) => k === f);

const UNIT = {
  maxMessageChars: "ui.units.characters",
  maxMessagesPerPlan: "ui.units.messages",
  maxMessagesPerHour: "ui.units.messages",
  answerTimeoutMin: "ui.units.minutes",
} as const satisfies Record<LimitKey, string>;

const minutes = (l: DiscussionLimits) => Math.max(1, Math.round(l.answerTimeoutSec / 60));
const fromLimits = (l: DiscussionLimits): Record<LimitKey, number> => ({
  maxMessageChars: l.maxMessageChars,
  maxMessagesPerPlan: l.maxMessagesPerPlan,
  maxMessagesPerHour: l.maxMessagesPerHour,
  answerTimeoutMin: minutes(l),
});

/**
 * The Owner's limits of the plan discussion with the AI (KIN-43/44), on the Agents page. KIN-408: each limit is a
 * slider with its unit, the server's range and a reset to the default; a value is saved once, when a move ends, with
 * the whole set (the existing PUT). A refused value keeps its place with the reason on that slider.
 */
export function LimitsSection() {
  const { t } = useTranslation();
  const q = useDiscussionLimits();
  return (
    <Section title={t("planDiscussion.limitsTitle")} description={t("planDiscussion.limitsIntro")}>
      {q.data ? (
        <LimitSliders limits={q.data} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Loading />
      )}
    </Section>
  );
}

/** The changes of a save as the PUT takes them: the timeout in seconds. */
const toWire = (changes: Partial<Record<LimitKey, number>>): Partial<DiscussionLimits> =>
  Object.fromEntries(Object.entries(changes).map(([k, n]) => (k === "answerTimeoutMin" ? ["answerTimeoutSec", n * 60] : [k, n])));

function LimitSliders({ limits }: { limits: DiscussionLimits }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const save = useSaveDiscussionLimits();
  const enqueue = useSaveQueue();
  const [values, setValues] = useState(() => fromLimits(limits));
  const [errors, setErrors] = useState<Partial<Record<LimitKey, string>>>({});
  const [saving, setSaving] = useState<readonly LimitKey[]>([]);
  // Keys being moved or waiting to be saved keep what the Owner chose; the rest follow the server.
  const [moving, setMoving] = useState<ReadonlySet<LimitKey>>(new Set());
  const server = useRef(limits);
  const changes = useRef<Partial<Record<LimitKey, number>>>({});
  useEffect(() => {
    server.current = limits;
  }, [limits]);
  const [seen, setSeen] = useState(limits);
  if (seen !== limits) {
    setSeen(limits);
    const next = fromLimits(limits);
    setValues((old) => Object.fromEntries(LIMIT_KEYS.map((k) => [k, moving.has(k) ? old[k] : next[k]])) as Record<LimitKey, number>);
  }

  const settle = (keys: readonly LimitKey[]) =>
    setMoving((old) => new Set([...old].filter((k) => !keys.includes(k) || changes.current[k] !== undefined)));

  /** Sends every change not saved yet with the server's other values; one save at a time (useSaveQueue). */
  const job = async () => {
    const sent = { ...changes.current };
    const keys = Object.keys(sent) as LimitKey[];
    if (keys.length === 0) return;
    setSaving(keys);
    try {
      const l = await save.mutateAsync({ ...server.current, ...toWire(sent) });
      server.current = l;
      // A key moved again meanwhile stays to be saved by the next job.
      for (const k of keys) if (changes.current[k] === sent[k]) delete changes.current[k];
      notify(t("planDiscussion.limitsSaved"));
    } catch (err) {
      const field = isApiError(err, "validation") ? serverField(err.field) : undefined;
      // A refused field goes back to the saved value with the reason; any other failure does so for every key sent.
      // The Slider takes a value from outside as its committed one, so the same value can be committed again (and the
      // focus stays on it, which remounting it would lose).
      const failed = field ? [field] : keys;
      const saved = fromLimits(server.current);
      for (const k of failed) if (changes.current[k] === sent[k]) delete changes.current[k];
      setValues((old) => ({ ...old, ...Object.fromEntries(failed.map((k) => [k, saved[k]])) }));
      const message = (k: LimitKey) =>
        field ? t("planDiscussion.rangeError", { min: LIMIT_RANGES[k].min, max: LIMIT_RANGES[k].max }) : errorMessage(t, err);
      setErrors((old) => ({ ...old, ...Object.fromEntries(failed.map((k) => [k, message(k)])) }));
      if (field && changes.current[field] === undefined) enqueue(job); // the other values sent still need saving
    } finally {
      setSaving([]);
      settle(keys);
    }
  };

  const commit = (k: LimitKey, n: number) => {
    changes.current = { ...changes.current, [k]: n };
    setErrors((old) => ({ ...old, [k]: undefined }));
    enqueue(job);
  };

  return (
    <>
      <p className="limit-values">
        {LIMIT_KEYS.map((k) => `${t(`planDiscussion.limit_${k}`)}: ${numberFormat(i18n.language).format(values[k])} ${t(UNIT[k])}`).join(" · ")}
      </p>
      {/* KIN-279: the values on the page, the controls on demand, so the Agents page stays short (visual.e2e.ts). */}
      <details className="fold">
        <summary>{t("planDiscussion.limitsChange")}</summary>
        <div className="limit-sliders">
          {LIMIT_KEYS.map((k) => {
            const r = LIMIT_RANGES[k];
            return (
              <Slider
                key={k}
                label={t(`planDiscussion.limit_${k}`)}
                unit={t(UNIT[k])}
                min={r.min}
                max={r.max}
                step={r.step}
                value={values[k]}
                defaultValue={r.default}
                hint={t(`planDiscussion.limitHint_${k}`)}
                error={errors[k]}
                pending={saving.includes(k)}
                onChange={(n) => {
                  setMoving((old) => new Set(old).add(k));
                  setValues((old) => ({ ...old, [k]: n }));
                }}
                onCommit={(n) => commit(k, n)}
              />
            );
          })}
        </div>
      </details>
    </>
  );
}
