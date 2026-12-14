import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { ProjectAutonomy } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { pick } from "./result";
import { useSaveAutonomy } from "./api";
import { useMemberStarts, useSetMemberStarts } from "./memberStarts";

/**
 * Members of the project (KIN-384): may they start agents, and does what they start follow the setting above or ask the
 * Owner about every start and merge. Allowing either is confirmed and needs a step-up; taking it back works at once for
 * the first and is saved like the rest of the setting for the second.
 */
export function MembersCard({ projectId, a }: { projectId: string; a: ProjectAutonomy }) {
  const { t, i18n } = useTranslation();
  const q = useMemberStarts(projectId);
  const start = useSetMemberStarts(projectId);
  const follow = useSaveAutonomy(projectId);
  const m = q.data;
  if (!m) {
    return q.isError ? <ErrorState title={t("memberStarts.unknown")} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} /> : null;
  }
  const own = () => Object.fromEntries(a.repositories.flatMap((r) => (r.own ? [[r.repository, pick(r.own)]] : [])));
  return (
    <Card title={t("memberStarts.title")} headingLevel={3}>
      <Choice
        on={m.enabled}
        state={t(m.enabled ? "memberStarts.on" : m.decided ? "memberStarts.off" : "memberStarts.undecided")}
        by={m.setAt && t("autonomy.setBy", { by: m.setBy, at: formatDateTime(m.setAt, i18n.language) })}
        name="start"
        canEdit={m.canEdit}
        busy={start.isPending}
        save={(on) => start.mutateAsync(on)}
      />
      {(m.enabled || a.memberTasks) && (
        <Choice
          on={!!a.memberTasks}
          state={t(a.memberTasks ? "memberStarts.follow" : "memberStarts.ask")}
          by={a.memberTasks && t("autonomy.setBy", { by: a.memberTasks.by, at: formatDateTime(a.memberTasks.at, i18n.language) })}
          name="follow"
          canEdit={a.canEdit}
          busy={follow.isPending}
          save={(on) => follow.mutateAsync({ project: pick(a.project), repositories: own(), memberTasks: on, acknowledged: on ? a.exposures.map((e) => e.code) : [] })}
        >
          {a.exposures.length > 0 && (
            <ul>
              {a.exposures.map((e) => <li key={e.code}>{t(`autonomy.warn_${e.code}`, { repositories: e.repositories.join(", ") })}</li>)}
            </ul>
          )}
        </Choice>
      )}
    </Card>
  );
}

function Choice({ on, state, by, name, canEdit, busy, save, children }: {
  on: boolean;
  state: string;
  by?: string | null | false;
  name: "start" | "follow";
  canEdit: boolean;
  busy: boolean;
  save: (on: boolean) => Promise<unknown>;
  /** Warnings shown before it is allowed. */
  children?: React.ReactNode;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const [asking, setAsking] = useState(false);
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const [error, setError] = useState<string>();
  const to = on ? "off" : "on";
  async function put() {
    setError(undefined);
    try {
      await save(!on);
      notify(t(`memberStarts.${name}_saved_${to}`));
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else setError(errorMessage(t, err));
    } finally {
      setAsking(false);
    }
  }
  return (
    <div className="autonomy-members">
      <p>{state}</p>
      {by && <p className="muted small">{by}</p>}
      <FormAlert message={error} />
      {canEdit && <Button onClick={() => setAsking(true)} loading={busy}>{t(`memberStarts.${name}_${to}`)}</Button>}
      {asking && (
        <ConfirmDialog
          title={t(`memberStarts.${name}_title_${to}`)}
          text={t(`memberStarts.${name}_text_${to}`)}
          confirmLabel={t(`memberStarts.${name}_${to}`)}
          cancelLabel={t("autonomy.cancel")}
          tone="primary"
          busy={busy}
          onConfirm={() => void put()}
          onCancel={() => setAsking(false)}
        >
          {!on && children}
        </ConfirmDialog>
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t(`memberStarts.${name}_${to}`)}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void put();
          }}
        />
      )}
    </div>
  );
}
