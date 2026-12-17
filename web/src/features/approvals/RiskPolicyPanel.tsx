import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { RiskLevel, RiskPolicy, RiskRule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { SelectField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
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
    <>
      <ul className="policy-rules">
        {policy.rules.map((r) => (
          <li key={r.category} className="card">
            {t("riskPolicy.rule", { category: t(`approvals.category_${r.category}`), risk: r.risk })}
          </li>
        ))}
      </ul>
      <p className="muted">{t("riskPolicy.withReview")}</p>
    </>
  );
}

// Only the risk is editable: the paths behind each category stay as stored (KIN-512).
const withRisk = (rules: RiskRule[], i: number, risk: RiskLevel): RiskRule[] => rules.map((r, j) => (j === i ? { ...r, risk } : r));

function PolicyForm({ projectId, policy, onDone }: { projectId: string; policy: RiskPolicy; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveRiskPolicy(projectId);
  const [rules, setRules] = useState<RiskRule[]>(policy.rules);
  const [error, setError] = useState<string>();

  async function submit() {
    setError(undefined);
    try {
      await save.mutateAsync(rules);
      notify(t("riskPolicy.saved"));
      onDone();
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("riskPolicy.title")}
      saveLabel={t("riskPolicy.save")}
      size="lg"
      dirty={JSON.stringify(rules) !== JSON.stringify(policy.rules)}
      saving={save.isPending}
      error={error}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <div className="policy-rules">
        {rules.map((r, i) => {
          const name = t(`approvals.category_${r.category}`);
          return (
            <FieldGroup key={r.category} className="card" legend={name}>
              <SelectField
                label={t("riskPolicy.riskLabel", { category: name })}
                hint={t("riskPolicy.riskHint")}
                keepHint
                value={r.risk}
                onChange={(e) => setRules((rs) => withRisk(rs, i, e.target.value as RiskLevel))}
              >
                {levels.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </SelectField>
            </FieldGroup>
          );
        })}
      </div>
    </FormDialog>
  );
}
