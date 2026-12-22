import { useId, useRef, useState } from "react";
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
import { errorMessage, useShownData, validationMessage } from "../../ui/errors";
import { closeWhenRefused } from "../../ui/refusal";
import { useFieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { useResetRiskPolicy, useRiskPolicy, useSaveRiskPolicy } from "./policyApi";
import { ResetRulesDialog } from "./ResetRulesDialog";
import { matches, mayNotWait, missingPaths, nextRisk, pathLines, suspects, waits, wrongPath } from "./risk";
import "./approvals.css";
import { Intro } from "../../ui/Intro";

/** The project's deterministic risk policy: everyone here reads it, the Owner changes it in a dialog (KIN-315). */
export function RiskPolicyPanel({ projectId, canEdit }: { projectId: string; canEdit: boolean }) {
  const { t } = useTranslation();
  const policy = useRiskPolicy(projectId);
  const [editing, setEditing] = useState(false);
  const data = useShownData(policy);
  closeWhenRefused(policy, editing, () => setEditing(false));
  return (
    <Section
      title={t("riskPolicy.title")}
      actions={data && canEdit && <Button onClick={() => setEditing(true)}>{t("riskPolicy.change")}</Button>}
    >
      <Intro text={t("riskPolicy.intro")} more={t("riskPolicy.introMore")} />
      {policy.isPending ? (
        <Loading />
      ) : !data ? (
        <ErrorState message={errorMessage(t, policy.error)} onRetry={() => void policy.refetch()} />
      ) : (
        // A refetch that failed leaves the rules read before, and the dialog with what was typed in it (KIN-593).
        <>
          <p>{t(data.custom ? "riskPolicy.custom" : "riskPolicy.default")}</p>
          <Rules policy={data} />
          {!canEdit && <p className="muted">{t("riskPolicy.readOnly")}</p>}
          {editing && <PolicyForm projectId={projectId} policy={data} reload={policy.refetch} onDone={() => setEditing(false)} />}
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
            <div className="stack">
              <div>
                <StateBadge rule={r} />
              </div>
              <SuspectPaths paths={suspects(r)} />
            </div>
            {!matches(r) && <p className="muted small">{t("riskPolicy.noPaths")}</p>}
          </li>
        ))}
      </ul>
      <p className="muted">{t("riskPolicy.withReview")}</p>
    </>
  );
}

function StateBadge({ rule }: { rule: RiskRule }) {
  const { t } = useTranslation();
  if (!matches(rule) || !waits(rule.risk)) return <Badge>{t("riskPolicy.passes")}</Badge>;
  return mayNotWait(rule) ? <Badge tone="warning">{t("riskPolicy.mayNotWait")}</Badge> : <Badge tone="info">{t("riskPolicy.waits")}</Badge>;
}

/** The paths stored before the server checked them that do not work as written, each with its reason. */
function SuspectPaths({ paths }: { paths: NonNullable<RiskRule["suspect"]> }) {
  const { t } = useTranslation();
  if (paths.length === 0) return null;
  return (
    <div className="warning small">
      {paths.map((s) => (
        <p key={s.pattern}>
          <code>{s.pattern}</code>
          <br /> {t("riskPolicy.suspect")} {validationMessage(t, s.code)}
        </p>
      ))}
    </div>
  );
}

/** What the dialog edits of one rule; `text` holds its paths, one per line, as typed. */
interface Draft {
  category: RiskRule["category"];
  risk: RiskLevel;
  text: string;
}

const asRule = ({ category, risk, text }: Draft): RiskRule => ({ category, risk, patterns: pathLines(text) });
const draftsOf = (p: RiskPolicy): Draft[] => p.rules.map((r) => ({ category: r.category, risk: r.risk, text: r.patterns.join("\n") }));

function PolicyForm({ projectId, policy, reload, onDone }: {
  projectId: string;
  policy: RiskPolicy;
  reload: () => Promise<{ data?: RiskPolicy; error: unknown }>;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveRiskPolicy(projectId);
  const reset = useResetRiskPolicy(projectId);
  // The policy as the dialog opened: a switch put back returns its level, and the save names the version it is based on,
  // whatever a refetch brings meanwhile.
  const [base, setBase] = useState(policy);
  const [drafts, setDrafts] = useState(() => draftsOf(policy));
  const [error, setError] = useState<string>();
  // What was refused because the rules had been changed elsewhere.
  const [changed, setChanged] = useState<"save" | "reset">();
  const [resetting, setResetting] = useState(false);
  const [loading, setLoading] = useState(false);
  const [opened, setOpened] = useState<Partial<Record<RiskRule["category"], boolean>>>({});
  const [order] = useState(() => policy.rules.map((r) => r.category));
  const notice = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLFieldSetElement>(null);
  const wrong = useFieldErrors(order);
  const rules = drafts.map(asRule);
  const dirty = JSON.stringify(rules) !== JSON.stringify(draftsOf(base).map(asRule));
  const change = (i: number, d: Partial<Draft>) => setDrafts((ds) => ds.map((x, j) => (j === i ? { ...x, ...d } : x)));

  /** Says at a category's paths what is wrong with them, every time: the fold may have been closed since the last one. */
  function refuse(category: RiskRule["category"], text: string) {
    // At once: a field in a closed fold cannot take the focus.
    flushSync(() => {
      setOpened((o) => ({ ...o, [category]: true }));
      wrong.show({ [category]: text });
    });
    // The words stand under the field: the focus alone would leave them below the edge of a phone's dialog.
    list.current?.querySelector(".field-error")?.scrollIntoView?.({ block: "nearest" });
  }

  async function submit() {
    // Nothing to save: sent, it would turn the default rules into the project's own copy of them.
    if (!dirty) return onDone();
    setError(undefined);
    try {
      await save.mutateAsync({ version: base.version, rules });
      notify(t("riskPolicy.saved"));
      onDone();
    } catch (err) {
      if (isApiError(err, "policy_changed")) return refuseStale("save");
      const place = isApiError(err, "validation") ? wrongPath(err.field, rules) : undefined;
      const reason = isApiError(err) ? validationMessage(t, err.detail) : undefined;
      if (place && reason) refuse(place.category, place.path === undefined ? reason : t("riskPolicy.wrongPath", { path: place.path, reason }));
      else setError(errorMessage(t, err));
    }
  }

  function refuseStale(what: "save" | "reset") {
    flushSync(() => {
      setResetting(false);
      setChanged(what);
    });
    notice.current?.focus();
  }

  async function backToDefaults() {
    setError(undefined);
    try {
      await reset.mutateAsync({ version: base.version, defaultsVersion: base.defaultsVersion });
      notify(t("riskPolicy.resetDone"));
      onDone();
    } catch (err) {
      if (isApiError(err, "policy_changed")) return refuseStale("reset");
      setResetting(false);
      setError(errorMessage(t, err));
    }
  }

  async function loadCurrent() {
    setError(undefined);
    setLoading(true);
    const now = await reload();
    setLoading(false);
    // Failed: what was typed stays, and so does the offer.
    if (now.error || !now.data) return setError(errorMessage(t, now.error));
    const current = now.data;
    flushSync(() => {
      setBase(current);
      setDrafts(draftsOf(current));
      wrong.show({});
      setChanged(undefined);
    });
    list.current?.focus();
  }

  return (
    <>
      <FormDialog
        title={t("riskPolicy.title")}
        saveLabel={t("riskPolicy.save")}
        size="lg"
        dirty={dirty}
        saving={save.isPending}
        error={error}
        onSubmit={() => void submit()}
        onClose={onDone}
        actions={
          base.custom && !changed && (
            <Button variant="ghost" onClick={() => setResetting(true)}>
              {t("riskPolicy.reset")}
            </Button>
          )
        }
      >
        {changed && (
          <div ref={notice} tabIndex={-1} role="alert" className="warning">
            <p>{t(changed === "save" ? "riskPolicy.changedMeanwhile" : "riskPolicy.resetChangedMeanwhile")}</p>
            <Button size="sm" loading={loading} loadingText={t("app.loading")} onClick={() => void loadCurrent()}>
              {t("riskPolicy.loadCurrent")}
            </Button>
          </div>
        )}
        {!base.custom && !changed && <p>{t("riskPolicy.leavesDefaults")}</p>}
        <p className="muted">{t("riskPolicy.withReview")}</p>
        <FieldGroup ref={list} legend={t("riskPolicy.listTitle")}>
          <div className="stack">
            {drafts.map((d, i) => (
              <CategoryFields
                key={d.category}
                draft={d}
                stored={base.rules[i]!}
                recommended={base.defaults.find((r) => r.category === d.category)?.patterns ?? []}
                error={wrong.errors[d.category]}
                open={opened[d.category] ?? false}
                onOpen={(open) => setOpened((o) => ({ ...o, [d.category]: open }))}
                max={base.maxPatterns}
                onTooMany={(text) => refuse(d.category, text)}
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
      {resetting && (
        <ResetRulesDialog
          rules={base.rules}
          defaults={base.defaults}
          unsaved={dirty}
          busy={reset.isPending}
          onConfirm={() => void backToDefaults()}
          onCancel={() => setResetting(false)}
        />
      )}
    </>
  );
}

/** One category: whether it waits, the missing recommended paths in one press, and its paths folded for who wants to see them. */
function CategoryFields({ draft, stored, recommended, max, error, open, onOpen, pathsRef, onTooMany, onChange }: {
  draft: Draft;
  stored: RiskRule;
  recommended: string[];
  /** How many paths the server takes. */
  max: number;
  error?: string;
  open: boolean;
  onOpen: (open: boolean) => void;
  onTooMany: (text: string) => void;
  pathsRef: (el: HTMLElement | null) => void;
  onChange: (next: Partial<Draft>) => void;
}) {
  const { t } = useTranslation();
  const id = useId();
  const box = useRef<HTMLButtonElement>(null);
  const rule = asRule(draft);
  const name = t(`approvals.category_${draft.category}`);
  const missing = missingPaths(rule.patterns, recommended);

  function recommend() {
    const patterns = [...rule.patterns, ...missing]; // the Owner's own stay
    if (patterns.length > max) return onTooMany(t("riskPolicy.recommendTooMany", { max, total: patterns.length }));
    // A category that came without paths could not wait: whoever sets them wants it to. Else the switch stays as it is.
    const risk = matches(rule) || matches(stored) ? draft.risk : nextRisk(stored.risk, draft.category, true);
    onChange({ text: patterns.join("\n"), risk });
    queueMicrotask(() => box.current?.focus()); // the button is gone once no recommended path is missing
  }

  return (
    <div className="card">
      {/* Without paths nothing matches, so a switch that is on could only look protective. */}
      <Checkbox
        ref={box}
        checked={matches(rule) && waits(draft.risk)}
        disabled={!matches(rule)}
        note={matches(rule) ? t(waits(draft.risk) && mayNotWait(rule, stored.suspect) ? "riskPolicy.mayNotWait" : "riskPolicy.switchNote") : undefined}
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
        <SuspectPaths paths={suspects(rule, stored.suspect)} />
      </div>
      {missing.length > 0 && (
        <div className="row">
          {matches(rule) && <span className="muted small">{t("riskPolicy.someMissing")}</span>}
          <Button size="sm" aria-label={t("riskPolicy.recommendFor", { category: name })} onClick={recommend}>
            {t("riskPolicy.recommend")}
          </Button>
        </div>
      )}
      <details className="fold" open={open} onToggle={(e) => onOpen(e.currentTarget.open)}>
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
