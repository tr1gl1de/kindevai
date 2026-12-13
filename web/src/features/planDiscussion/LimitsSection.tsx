import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { DiscussionLimits } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { DescriptionList } from "../../ui/DescriptionList";
import { TextField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useDiscussionLimits, useSaveDiscussionLimits } from "./api";

type Key = "maxMessageChars" | "maxMessagesPerPlan" | "maxMessagesPerHour" | "answerTimeoutMin";

/** Ranges the server enforces (KIN-43 DiscussionLimits.Validate). */
const ranges: Record<Key, [number, number]> = {
  maxMessageChars: [1, 8000],
  maxMessagesPerPlan: [1, 1000],
  maxMessagesPerHour: [1, 1000],
  answerTimeoutMin: [1, 60],
};
const order: Key[] = ["maxMessageChars", "maxMessagesPerPlan", "maxMessagesPerHour", "answerTimeoutMin"];
/** The server names the timeout field answerTimeout. */
const serverField = (f: string | undefined): Key | undefined =>
  f === "answerTimeout" ? "answerTimeoutMin" : order.find((k) => k === f);

/** The Owner's limits of the plan discussion with the AI (KIN-43/44), on the Agents page: the values, the form on demand. */
export function LimitsSection() {
  const { t } = useTranslation();
  const q = useDiscussionLimits();
  const [editing, setEditing] = useState(false);
  return (
    <Section
      title={t("planDiscussion.limitsTitle")}
      description={t("planDiscussion.limitsIntro")}
      actions={
        q.data && (
          <Button size="sm" onClick={() => setEditing(true)}>
            {t("planDiscussion.limitsChange")}
          </Button>
        )
      }
    >
      {q.data ? (
        <DescriptionList items={order.map((k) => ({ label: t(`planDiscussion.limit_${k}`), value: k === "answerTimeoutMin" ? minutes(q.data) : q.data[k] }))} />
      ) : q.isError ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : (
        <Loading />
      )}
      {editing && q.data && <LimitsForm limits={q.data} onDone={() => setEditing(false)} />}
    </Section>
  );
}

const minutes = (l: DiscussionLimits) => Math.max(1, Math.round(l.answerTimeoutSec / 60));

function LimitsForm({ limits, onDone }: { limits: DiscussionLimits; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveDiscussionLimits();
  const initialMin = String(minutes(limits));
  const [initial] = useState<Record<Key, string>>({
    maxMessageChars: String(limits.maxMessageChars),
    maxMessagesPerPlan: String(limits.maxMessagesPerPlan),
    maxMessagesPerHour: String(limits.maxMessagesPerHour),
    answerTimeoutMin: initialMin,
  });
  const [values, setValues] = useState(initial);
  const [submitted, setSubmitted] = useState(false);
  const [serverErrors, setServerErrors] = useState<Partial<Record<Key, string>>>({});
  const [error, setError] = useState<string>();
  const refs = useRef<Partial<Record<Key, HTMLInputElement | null>>>({});

  const check = (k: Key, v: string) => {
    const [lo, hi] = ranges[k];
    const n = Number(v);
    return /^\d+$/.test(v.trim()) && n >= lo && n <= hi ? undefined : t("planDiscussion.rangeError", { min: lo, max: hi });
  };
  const errors = Object.fromEntries(
    order.map((k) => [k, (submitted ? check(k, values[k]) : undefined) ?? serverErrors[k]]),
  ) as Partial<Record<Key, string>>;
  const invalid = order.filter((k) => errors[k]);

  const submit = () => {
    setSubmitted(true);
    setServerErrors({});
    setError(undefined);
    const bad = order.find((k) => check(k, values[k]));
    if (bad) {
      refs.current[bad]?.focus();
      return;
    }
    save.mutate(
      {
        maxMessageChars: Number(values.maxMessageChars),
        maxMessagesPerPlan: Number(values.maxMessagesPerPlan),
        maxMessagesPerHour: Number(values.maxMessagesPerHour),
        // An untouched timeout keeps its exact seconds (the field shows whole minutes).
        answerTimeoutSec: values.answerTimeoutMin === initialMin ? limits.answerTimeoutSec : Number(values.answerTimeoutMin) * 60,
      },
      {
        onSuccess: () => {
          notify(t("planDiscussion.limitsSaved"));
          onDone();
        },
        onError: (err) => {
          const k = isApiError(err, "validation") ? serverField(err.field) : undefined;
          if (k) {
            const [lo, hi] = ranges[k];
            setServerErrors({ [k]: t("planDiscussion.rangeError", { min: lo, max: hi }) });
            refs.current[k]?.focus();
            return;
          }
          setError(errorMessage(t, err));
        },
      },
    );
  };

  return (
    <FormDialog
      title={t("planDiscussion.limitsTitle")}
      saveLabel={t("planDiscussion.limitsSave")}
      dirty={order.some((k) => values[k] !== initial[k])}
      saving={save.isPending}
      error={invalid.length > 0 ? t("form.summary", { count: invalid.length }) : error}
      onSubmit={submit}
      onClose={onDone}
    >
      {order.map((k) => (
        <TextField
          key={k}
          ref={(el) => {
            refs.current[k] = el;
          }}
          label={t(`planDiscussion.limit_${k}`)}
          hint={`${t(`planDiscussion.limitHint_${k}`)} ${t("planDiscussion.rangeHint", { min: ranges[k][0], max: ranges[k][1] })}`}
          error={errors[k]}
          keepHint
          type="number"
          inputMode="numeric"
          min={ranges[k][0]}
          max={ranges[k][1]}
          value={values[k]}
          onChange={(e) => {
            const v = e.target.value;
            setValues((old) => ({ ...old, [k]: v }));
            setServerErrors((old) => ({ ...old, [k]: undefined }));
          }}
        />
      ))}
    </FormDialog>
  );
}
