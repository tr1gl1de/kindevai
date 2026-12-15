import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { DiscussionLimits } from "../../api/types";
import { Section } from "../../ui/Card";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { Slider } from "../../ui/Slider";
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

function LimitSliders({ limits }: { limits: DiscussionLimits }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveDiscussionLimits();
  const [values, setValues] = useState(() => fromLimits(limits));
  const [errors, setErrors] = useState<Partial<Record<LimitKey, string>>>({});
  const [saving, setSaving] = useState<LimitKey>();
  // A saved or refreshed set moves the sliders (React: adjusting state when a prop changes).
  const [seen, setSeen] = useState(limits);
  if (seen !== limits) {
    setSeen(limits);
    setValues(fromLimits(limits));
  }
  // Values sent and not answered yet: a second save in the meantime sends them too, so it never undoes the first.
  const inFlight = useRef<Partial<DiscussionLimits>>({});

  const commit = (k: LimitKey, n: number) => {
    const change: Partial<DiscussionLimits> = k === "answerTimeoutMin" ? { answerTimeoutSec: n * 60 } : { [k]: n };
    const sent = { ...inFlight.current, ...change };
    inFlight.current = sent;
    setErrors((old) => ({ ...old, [k]: undefined }));
    setSaving(k);
    save.mutate({ ...limits, ...sent }, {
      onSuccess: () => notify(t("planDiscussion.limitsSaved")),
      onError: (err) => {
        const field = isApiError(err, "validation") ? serverField(err.field) : undefined;
        const r = LIMIT_RANGES[field ?? k];
        setErrors((old) => ({ ...old, [field ?? k]: field ? t("planDiscussion.rangeError", { min: r.min, max: r.max }) : errorMessage(t, err) }));
      },
      onSettled: () => {
        if (inFlight.current === sent) inFlight.current = {};
        setSaving((s) => (s === k ? undefined : s));
      },
    });
  };

  return (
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
            pending={saving === k && save.isPending}
            onChange={(n) => setValues((old) => ({ ...old, [k]: n }))}
            onCommit={(n) => commit(k, n)}
          />
        );
      })}
    </div>
  );
}
