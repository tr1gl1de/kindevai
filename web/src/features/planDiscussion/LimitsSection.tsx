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
import { CHAT_LIMIT_KEYS, LIMIT_KEYS, LIMIT_RANGES, PLAN_LIMIT_KEYS, type LimitKey } from "./limits";
import { Disclosure } from "../../ui/Disclosure";
import "./planDiscussion.css";

/** The server names the fields in its own units (answerTimeout, chatAnswerTokens, …). */
const SERVER_FIELD: Record<string, LimitKey> = {
  answerTimeout: "answerTimeoutMin",
  chatAnswerTimeout: "chatAnswerTimeoutMin",
  chatAnswerTokens: "chatAnswerKTokens",
  chatQueueTimeout: "chatQueueTimeoutMin",
};
const serverField = (f: string | undefined): LimitKey | undefined =>
  f === undefined ? undefined : Object.hasOwn(SERVER_FIELD, f) ? SERVER_FIELD[f] : LIMIT_KEYS.find((k) => k === f);

const UNIT = {
  maxMessageChars: "ui.units.characters",
  maxMessagesPerPlan: "ui.units.messages",
  maxMessagesPerHour: "ui.units.messages",
  answerTimeoutMin: "ui.units.minutes",
  chatAnswerTimeoutMin: "ui.units.minutes",
  chatAnswerKTokens: "ui.units.kTokens",
  chatQueueTimeoutMin: "ui.units.minutes",
} as const satisfies Record<LimitKey, string>;

/** Whole units of a stored value, at least 1; a server without the field (before KIN-417) shows the default. */
const whole = (n: number | undefined, unit: number, k: LimitKey) =>
  n === undefined ? LIMIT_RANGES[k].default : Math.max(1, Math.round(n / unit));
const fromLimits = (l: DiscussionLimits): Record<LimitKey, number> => ({
  maxMessageChars: l.maxMessageChars,
  maxMessagesPerPlan: l.maxMessagesPerPlan,
  maxMessagesPerHour: l.maxMessagesPerHour,
  answerTimeoutMin: whole(l.answerTimeoutSec, 60, "answerTimeoutMin"),
  chatAnswerTimeoutMin: whole(l.chatAnswerTimeoutSec, 60, "chatAnswerTimeoutMin"),
  chatAnswerKTokens: whole(l.chatAnswerTokens, 1000, "chatAnswerKTokens"),
  chatQueueTimeoutMin: whole(l.chatQueueTimeoutSec, 60, "chatQueueTimeoutMin"),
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

/** How a slider's value goes into the PUT: the server's field and the factor of its unit. */
const WIRE: Partial<Record<LimitKey, [keyof DiscussionLimits, number]>> = {
  answerTimeoutMin: ["answerTimeoutSec", 60],
  chatAnswerTimeoutMin: ["chatAnswerTimeoutSec", 60],
  chatAnswerKTokens: ["chatAnswerTokens", 1000],
  chatQueueTimeoutMin: ["chatQueueTimeoutSec", 60],
};

/** The changes of a save as the PUT takes them: timeouts in seconds, tokens one by one. */
const toWire = (changes: Partial<Record<LimitKey, number>>): Partial<DiscussionLimits> =>
  Object.fromEntries(Object.entries(changes).map(([k, n]) => {
    const w = WIRE[k as LimitKey];
    return w ? [w[0], n * w[1]] : [k, n];
  }));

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

  // The queue wait spans minutes to a week: the usual choices one press away.
  const queuePresets = ([15, 60, 1440, 10080] as const).map((value) => ({ value, label: t(`planDiscussion.queuePreset_${value}`) }));
  const summary = (keys: readonly LimitKey[]) =>
    keys.map((k) => `${t(`planDiscussion.limit_${k}`)}: ${numberFormat(i18n.language).format(values[k])} ${t(UNIT[k], { count: values[k] })}`).join(" · ");
  const sliders = (keys: readonly LimitKey[]) =>
    keys.map((k) => {
      const r = LIMIT_RANGES[k];
      return (
        <Slider
          key={k}
          label={t(`planDiscussion.limit_${k}`)}
          unit={(n) => t(UNIT[k], { count: n })}
          min={r.min}
          max={r.max}
          step={r.step}
          value={values[k]}
          defaultValue={r.default}
          hint={t(`planDiscussion.limitHint_${k}`)}
          error={errors[k]}
          pending={saving.includes(k)}
          presets={k === "chatQueueTimeoutMin" ? queuePresets : undefined}
          onChange={(n) => {
            setMoving((old) => new Set(old).add(k));
            setValues((old) => ({ ...old, [k]: n }));
          }}
          onCommit={(n) => commit(k, n)}
        />
      );
    });

  return (
    <>
      <p className="limit-values">{summary(PLAN_LIMIT_KEYS)}</p>
      {/* KIN-421: the task chat's answers and queue, with the same limits per person and message length. */}
      <p className="limit-values">{summary(CHAT_LIMIT_KEYS)}</p>
      {/* KIN-279: the values on the page, the controls on demand, so the Agents page stays short (visual.e2e.ts). */}
      <Disclosure title={t("planDiscussion.limitsChange")}>
        <div className="limit-sliders">{sliders(PLAN_LIMIT_KEYS)}</div>
        <h3 className="limit-group">{t("planDiscussion.limitsChat")}</h3>
        <div className="limit-sliders">{sliders(CHAT_LIMIT_KEYS)}</div>
      </Disclosure>
    </>
  );
}
