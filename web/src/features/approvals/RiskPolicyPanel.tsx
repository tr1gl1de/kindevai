import { useEffect, useId, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { RiskLevel, RiskPolicy, RiskRule } from "../../api/types";
import { Button } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Badge } from "../../ui/Badge";
import { Checkbox } from "../../ui/Choice";
import { TextAreaField } from "../../ui/Field";
import { FieldGroup } from "../../ui/FieldGroup";
import { FormDialog } from "../../ui/FormDialog";
import { ErrorState, Loading } from "../../ui/feedback";
import { errorMessage, validationMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useRiskPolicy, useSaveRiskPolicy } from "./api";
import { matches, nextRisk, pathLines, samePaths, waits, wrongPath } from "./risk";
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

/** What the dialog edits of one rule; `text` holds its paths, one per line, as typed. */
interface Draft {
  category: RiskRule["category"];
  risk: RiskLevel;
  text: string;
}

const asRule = ({ category, risk, text }: Draft): RiskRule => ({ category, risk, patterns: pathLines(text) });

function PolicyForm({ projectId, policy, onDone }: { projectId: string; policy: RiskPolicy; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveRiskPolicy(projectId);
  // The policy as the dialog opened: a switch put back returns its level, whatever a refetch brings meanwhile.
  const [stored] = useState<RiskRule[]>(policy.rules);
  const [drafts, setDrafts] = useState<Draft[]>(() => stored.map((r) => ({ category: r.category, risk: r.risk, text: r.patterns.join("\n") })));
  const [error, setError] = useState<string>();
  const [order] = useState(() => stored.map((r) => r.category));
  const wrong = useFieldErrors(order);
  const rules = drafts.map(asRule);
  const dirty = JSON.stringify(rules) !== JSON.stringify(stored);
  const change = (i: number, d: Partial<Draft>) => setDrafts((ds) => ds.map((x, j) => (j === i ? { ...x, ...d } : x)));

  async function submit() {
    // Nothing to save: sent, it would turn the default rules into the project's own copy of them.
    if (!dirty) return onDone();
    setError(undefined);
    try {
      await save.mutateAsync(rules);
      notify(t("riskPolicy.saved"));
      onDone();
    } catch (err) {
      const place = isApiError(err, "validation") ? wrongPath(err.field, rules) : undefined;
      const reason = isApiError(err) ? validationMessage(t, err.detail) : undefined;
      if (place && reason) {
        const text = place.path === undefined ? reason : t("riskPolicy.wrongPath", { path: place.path, reason });
        flushSync(() => wrong.show({ [place.category]: text })); // the fold is open before the field gets the focus
      } else setError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("riskPolicy.title")}
      saveLabel={t("riskPolicy.save")}
      size="lg"
      dirty={dirty}
      saving={save.isPending}
      error={error}
      onSubmit={() => void submit()}
      onClose={onDone}
    >
      <p className="muted">{t("riskPolicy.withReview")}</p>
      <FieldGroup legend={t("riskPolicy.listTitle")}>
        <div className="stack">
          {drafts.map((d, i) => (
            <CategoryFields
              key={d.category}
              draft={d}
              stored={stored[i]!}
              recommended={policy.defaults.find((r) => r.category === d.category)?.patterns ?? []}
              error={wrong.errors[d.category]}
              pathsRef={wrong.register(d.category)}
              onChange={(next) => {
                if (next.text !== undefined) wrong.clear(d.category);
                change(i, next);
              }}
            />
          ))}
        </div>
      </FieldGroup>
    </FormDialog>
  );
}

/** One category: whether it waits, the recommended paths in one press, and its paths folded for who wants to see them. */
function CategoryFields({ draft, stored, recommended, error, pathsRef, onChange }: {
  draft: Draft;
  stored: RiskRule;
  recommended: string[];
  error?: string;
  pathsRef: (el: HTMLElement | null) => void;
  onChange: (next: Partial<Draft>) => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const box = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const fold = useRef<HTMLDetailsElement>(null);
  // The refusal stands under the field: the focus alone would leave it below the edge of a phone's dialog.
  useEffect(() => {
    if (error) fold.current?.scrollIntoView?.({ block: "nearest" });
  }, [error]);
  const rule = asRule(draft);
  const name = t(`approvals.category_${draft.category}`);
  const own = recommended.length > 0 && !samePaths(rule.patterns, recommended);

  function recommend() {
    // A category that came without paths could not wait: whoever sets them wants it to. Else the switch stays as it is.
    const risk = matches(rule) || matches(stored) ? draft.risk : nextRisk(stored.risk, draft.category, true);
    onChange({ text: recommended.join("\n"), risk });
    queueMicrotask(() => box.current?.focus()); // the button is gone once the paths are the recommended ones
  }

  return (
    <div className="card">
      {/* Without paths nothing matches, so a switch that is on could only look protective. */}
      <Checkbox
        ref={box}
        checked={matches(rule) && waits(draft.risk)}
        disabled={!matches(rule)}
        note={matches(rule) ? t("riskPolicy.switchNote") : undefined}
        aria-describedby={matches(rule) ? undefined : `${id}-none`}
        onCheckedChange={(on) => onChange({ risk: nextRisk(stored.risk, draft.category, on) })}
      >
        <strong>{name}</strong>
      </Checkbox>
      <div aria-live="polite">
        {!matches(rule) && (
          <p id={`${id}-none`} className="warning">
            {t("riskPolicy.noPaths")}
          </p>
        )}
      </div>
      {own && (
        <div className="row">
          {matches(rule) && <span className="muted small">{t("riskPolicy.ownPaths")}</span>}
          <Button size="sm" aria-label={t("riskPolicy.recommendFor", { category: name })} onClick={recommend}>
            {t("riskPolicy.recommend")}
          </Button>
        </div>
      )}
      <details ref={fold} className="fold" open={open || !!error} onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary>
          {t("riskPolicy.pathsFold")}
          <span className="visually-hidden">: {name}</span>
        </summary>
        <TextAreaField
          ref={pathsRef}
          label={t("riskPolicy.pathsLabel")}
          hint={t("riskPolicy.pathsHint")}
          error={error}
          keepHint
          rows={5}
          spellCheck={false}
          autoComplete="off"
          className="mono"
          value={draft.text}
          onChange={(e) => onChange({ text: e.target.value })}
        />
      </details>
    </div>
  );
}
