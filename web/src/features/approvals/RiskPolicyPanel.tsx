import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import type { RiskPolicy, RiskRule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Badge } from "../../ui/Badge";
import { Checkbox } from "../../ui/Choice";
import { FieldGroup } from "../../ui/FieldGroup";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { useRiskPolicy, useSaveRiskPolicy } from "./api";
import { matches, nextRisk, waits } from "./risk";
import "./approvals.css";
import { Intro } from "../../ui/Intro";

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
  const id = useId();
  return (
    <>
      <p id={id}>
        <strong>{t("riskPolicy.listTitle")}</strong>
      </p>
      <ul className="policy-rules" aria-labelledby={id}>
        {policy.rules.map((r) => (
          <li key={r.category} className="card">
            <p>
              <strong>{t(`approvals.category_${r.category}`)}</strong>
            </p>
            <Badge tone={matches(r) && waits(r.risk) ? "info" : "neutral"}>{t(matches(r) && waits(r.risk) ? "riskPolicy.waits" : "riskPolicy.passes")}</Badge>
            {!matches(r) && <p className="muted small">{t("riskPolicy.noPaths")}</p>}
          </li>
        ))}
      </ul>
      <p className="muted">{t("riskPolicy.withReview")}</p>
    </>
  );
}

// Only whether a category waits is editable: the paths behind it stay as stored (KIN-512).
function PolicyForm({ projectId, policy, onDone }: { projectId: string; policy: RiskPolicy; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveRiskPolicy(projectId);
  // The policy as the dialog opened: a switch put back returns its level, whatever a refetch brings meanwhile.
  const [stored] = useState<RiskRule[]>(policy.rules);
  const [rules, setRules] = useState(stored);
  const [error, setError] = useState<string>();
  const set = (i: number, on: boolean) =>
    setRules((rs) => rs.map((r, j) => (j === i ? { ...r, risk: nextRisk(stored[j]!.risk, r.category, on) } : r)));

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
      dirty={JSON.stringify(rules) !== JSON.stringify(stored)}
      saving={save.isPending}
      error={error}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <p className="muted">{t("riskPolicy.withReview")}</p>
      <FieldGroup legend={t("riskPolicy.listTitle")}>
        <div className="stack">
          {rules.map((r, i) => (
            <div key={r.category} className="card">
              {/* The paths are not edited here, so a switch without any could only look protective. */}
              <Checkbox checked={matches(r) && waits(r.risk)} disabled={!matches(r)} note={t(matches(r) ? "riskPolicy.switchNote" : "riskPolicy.noPaths")}
                onCheckedChange={(on) => set(i, on)}>
                <strong>{t(`approvals.category_${r.category}`)}</strong>
              </Checkbox>
            </div>
          ))}
        </div>
      </FieldGroup>
    </FormDialog>
  );
}
