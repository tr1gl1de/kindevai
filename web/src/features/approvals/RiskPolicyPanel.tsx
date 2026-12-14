import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { RiskCategory, RiskLevel, RiskPolicy, RiskRule } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { SelectField, TextAreaField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage, validationMessage } from "../../ui/errors";
import { FieldGroup } from "../../ui/FieldGroup";
import { useNotify } from "../../ui/notify";
import { useRiskPolicy, useSaveRiskPolicy } from "./api";
import "./approvals.css";
import { Intro } from "../../ui/Intro";

const levels: RiskLevel[] = ["L0", "L1", "L2", "L3"];

/** The project's deterministic risk policy: everyone here reads it, the Owner changes it in a dialog (KIN-315). */
export function RiskPolicyPanel({ projectId, canEdit }: { projectId: string; canEdit: boolean }) {
  const { t } = useTranslation();
  const policy = useRiskPolicy(projectId);
  const [editing, setEditing] = useState(false);
  return (
    <Section
      title={t("riskPolicy.title")}
      actions={policy.isSuccess && canEdit && <Button onClick={() => setEditing(true)}>{t("riskPolicy.change")}</Button>}
    >
      <Intro text={t("riskPolicy.intro")} more={t("riskPolicy.introMore")} />
      {policy.isPending ? (
        <Loading />
      ) : policy.isError ? (
        <ErrorState message={errorMessage(t, policy.error)} onRetry={() => void policy.refetch()} />
      ) : (
        <>
          <p>{t(policy.data.custom ? "riskPolicy.custom" : "riskPolicy.default")}</p>
          <Rules policy={policy.data} />
          {!canEdit && <p className="muted">{t("riskPolicy.readOnly")}</p>}
          {editing && <PolicyForm projectId={projectId} policy={policy.data} onDone={() => setEditing(false)} />}
        </>
      )}
    </Section>
  );
}

function Rules({ policy }: { policy: RiskPolicy }) {
  const { t } = useTranslation();
  return (
    <div className="policy-rules">
      {policy.rules.map((r) => (
        <div key={r.category} className="card">
          <h3>
            {t(`approvals.category_${r.category}`)} · <Badge>{r.risk}</Badge>
          </h3>
          {r.patterns.length ? (
            <ul className="paths">
              {r.patterns.map((p) => (
                <li key={p}>
                  <code>{p}</code>
                </li>
              ))}
            </ul>
          ) : (
            <p className="muted">{t("riskPolicy.none")}</p>
          )}
        </div>
      ))}
    </div>
  );
}

interface Draft {
  category: RiskCategory;
  risk: RiskLevel;
  text: string;
}

const toDraft = (r: RiskRule): Draft => ({ category: r.category, risk: r.risk, text: r.patterns.join("\n") });
const toRule = (d: Draft): RiskRule => ({
  category: d.category,
  risk: d.risk,
  patterns: d.text
    .split("\n")
    .map((s) => s.trim())
    .filter(Boolean),
});

function PolicyForm({ projectId, policy, onDone }: { projectId: string; policy: RiskPolicy; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveRiskPolicy(projectId);
  const [drafts, setDrafts] = useState<Draft[]>(() => policy.rules.map(toDraft));
  const [fieldErrors, setFieldErrors] = useState<Record<number, string>>({});
  const [error, setError] = useState<string>();
  const refs = useRef<(HTMLTextAreaElement | null)[]>([]);

  const update = (i: number, patch: Partial<Draft>) => setDrafts((ds) => ds.map((d, j) => (j === i ? { ...d, ...patch } : d)));

  async function submit() {
    setError(undefined);
    setFieldErrors({});
    try {
      await save.mutateAsync(drafts.map(toRule));
      notify(t("riskPolicy.saved"));
      onDone();
    } catch (err) {
      const m = isApiError(err, "validation") ? /^rules\[(\d+)\]/.exec(err.field ?? "") : null;
      if (m && isApiError(err)) {
        const i = Number(m[1]);
        setFieldErrors({ [i]: validationMessage(t, err.detail) ?? t("errors.unknown") });
        setError(t("form.summary", { count: 1 }));
        refs.current[i]?.focus();
        return;
      }
      setError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("riskPolicy.title")}
      saveLabel={t("riskPolicy.save")}
      size="lg"
      dirty={JSON.stringify(drafts.map(toRule)) !== JSON.stringify(policy.rules)}
      saving={save.isPending}
      error={error}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <div className="policy-rules">
        {drafts.map((d, i) => {
          const name = t(`approvals.category_${d.category}`);
          return (
            <FieldGroup key={d.category} className="card" legend={name}>
              <SelectField
                label={t("riskPolicy.riskLabel", { category: name })}
                value={d.risk}
                onChange={(e) => update(i, { risk: e.target.value as RiskLevel })}
              >
                {levels.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </SelectField>
              <TextAreaField
                ref={(el) => {
                  refs.current[i] = el;
                }}
                label={t("riskPolicy.patternsLabel", { category: name })}
                hint={t("riskPolicy.patternsHint")}
                keepHint
                error={fieldErrors[i]}
                rows={4}
                spellCheck={false}
                value={d.text}
                onChange={(e) => update(i, { text: e.target.value })}
              />
            </FieldGroup>
          );
        })}
      </div>
    </FormDialog>
  );
}
