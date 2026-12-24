import { useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import type { AgentBinding, AgentChoice, AgentCli, BindingStrategy } from "../../api/types";
import { Button } from "../../ui/Button";
import { DataTable, type Column } from "../../ui/DataTable";
import { SelectField, TextField } from "../../ui/Field";
import { FormDialog } from "../../ui/FormDialog";
import { errorMessage, validationMessage } from "../../ui/errors";
import { FieldGroup } from "../../ui/FieldGroup";
import { useNotify } from "../../ui/notify";
import { useResetBinding, useSaveBinding, type AgentScope } from "./api";
import "./agents.css";

const clis: AgentCli[] = ["claude", "codex"];

const bindingErrors = ["agent_unknown", "model_format", "duplicate_choice", "too_many_fallbacks", "strategy_reviewer_only", "strategy_unknown"] as const;

/** Message for a binding validation code from the server. */
function bindingError(t: TFunction, code: string | undefined): string {
  const known = bindingErrors.find((c) => c === code);
  return known ? t(`agents.err_${known}`) : (validationMessage(t, code) ?? t("errors.unknown"));
}
const maxFallbacks = 4;

/** Who does each part of a task in a scope: the main program and the spare ones; "Change" opens the form (KIN-279). */
export function BindingsEditor({ scope, bindings }: { scope: AgentScope; bindings: AgentBinding[] }) {
  const { t } = useTranslation();
  const [editing, setEditing] = useState<AgentBinding>();
  const choice = (c: AgentChoice) => (
    <>
      {t(`agents.cli_${c.agent}`)}
      {c.model && <span className="muted"> {c.model}</span>}
    </>
  );
  const columns: Column<AgentBinding>[] = [
    {
      key: "role",
      header: t("agents.roleColumn"),
      render: (b) => (
        <>
          <strong>{t(`agents.role_${b.role}`)}</strong>
          <span className="muted small role-hint">{t(`agents.roleHint_${b.role}`)}</span>
        </>
      ),
    },
    { key: "primary", inList: "facts", header: t("agents.primary"), render: (b) => choice(b.primary) },
    {
      key: "fallback",
      header: t("agents.fallbackColumn"),
      render: (b) =>
        b.fallback.length === 0 ? (
          <span className="muted">{t("agents.noFallback")}</span>
        ) : (
          <ol className="plain-list">
            {b.fallback.map((c, i) => (
              <li key={i}>{choice(c)}</li>
            ))}
          </ol>
        ),
    },
    { key: "source", hideBelow: 600, header: t("agents.sourceColumn"), render: (b) => t(`agents.source_${b.source}`) },
    {
      key: "actions",
      inList: "actions",
      hideHeader: true,
      className: "cell-actions",
      header: t("agents.actionsColumn"),
      render: (b) => (
        <Button size="sm" aria-label={t("agents.changeRole", { role: t(`agents.role_${b.role}`) })} onClick={() => setEditing(b)}>
          {t("agents.change")}
        </Button>
      ),
    },
  ];
  return (
    <>
      <DataTable caption={t("agents.bindingsTitle")} columns={columns} rows={bindings} rowKey={(b) => b.role} listBelow={520} />
      {editing && <BindingForm scope={scope} binding={editing} onDone={() => setEditing(undefined)} />}
    </>
  );
}

function BindingForm({ scope, binding, onDone }: { scope: AgentScope; binding: AgentBinding; onDone: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveBinding(scope);
  const reset = useResetBinding(scope);
  const initial = [binding.primary, ...binding.fallback];
  const [chain, setChain] = useState<AgentChoice[]>(initial);
  const [strategy, setStrategy] = useState<BindingStrategy>(binding.strategy);
  const [error, setError] = useState<string>();
  const [fieldError, setFieldError] = useState<{ index: number; message: string }>();
  const role = t(`agents.role_${binding.role}`);
  const global = scope.projectId === undefined;
  const own = binding.source === (global ? "global" : "project");

  // The server's mark belongs to one link of the chain: it goes when that link changes and moves with it (KIN-635).
  const unmark = () => {
    setFieldError(undefined);
    setError(undefined);
  };
  const update = (i: number, patch: Partial<AgentChoice>) => {
    if (fieldError?.index === i) unmark();
    setChain((c) => c.map((x, j) => (j === i ? { ...x, ...patch } : x)));
  };
  const remove = (i: number) => {
    if (fieldError?.index === i) unmark();
    else if (fieldError && fieldError.index > i) setFieldError({ ...fieldError, index: fieldError.index - 1 });
    setChain((c) => c.filter((_, j) => j !== i));
  };

  async function submit() {
    setError(undefined);
    setFieldError(undefined);
    const [primary, ...fallback] = chain;
    try {
      await save.mutateAsync({ role: binding.role, body: { primary: primary!, fallback, strategy } });
      notify(t("agents.bindingSaved", { role }));
      onDone();
    } catch (err) {
      if (isApiError(err, "validation")) {
        const m = /^(primary|fallback\[(\d+)\])/.exec(err.field ?? "");
        if (m) {
          setFieldError({ index: m[1] === "primary" ? 0 : Number(m[2]) + 1, message: bindingError(t, err.detail) });
          setError(t("form.summary", { count: 1 }));
        } else setError(bindingError(t, err.detail));
      } else setError(errorMessage(t, err));
    }
  }

  async function doReset() {
    setError(undefined);
    try {
      await reset.mutateAsync(binding.role);
      notify(t("agents.bindingReset", { role }));
      onDone();
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  return (
    <FormDialog
      title={t("agents.editRole", { role })}
      saveLabel={t("agents.saveBinding")}
      dirty={JSON.stringify([chain, strategy]) !== JSON.stringify([initial, binding.strategy])}
      saving={save.isPending}
      error={error}
      onSubmit={() => void submit()}
      onClose={onDone}
      actions={
        own && (
          <Button variant="ghost" disabled={reset.isPending} onClick={() => void doReset()}>
            {t(global ? "agents.resetDefault" : "agents.resetInherit")}
          </Button>
        )
      }
    >
      {chain.map((c, i) => (
        <FieldGroup key={i} className="choice" legend={i === 0 ? t("agents.primary") : t("agents.fallbackN", { n: i })}>
          <SelectField
            label={t("agents.cliLabel")}
            value={c.agent}
            error={fieldError?.index === i ? fieldError.message : undefined}
            onChange={(e) => update(i, { agent: e.target.value as AgentCli })}
          >
            {clis.map((a) => (
              <option key={a} value={a}>
                {t(`agents.cli_${a}`)}
              </option>
            ))}
          </SelectField>
          <TextField
            label={t("agents.modelLabel")}
            hint={i === 0 ? t("agents.modelHint") : undefined}
            value={c.model}
            spellCheck={false}
            autoCapitalize="none"
            autoComplete="off"
            onChange={(e) => update(i, { model: e.target.value })}
          />
          {i > 0 && (
            <Button variant="ghost" size="sm" onClick={() => remove(i)}>
              {t("agents.removeFallback", { n: i })}
            </Button>
          )}
        </FieldGroup>
      ))}
      {chain.length <= maxFallbacks && (
        <div>
          <Button onClick={() => setChain((x) => [...x, { agent: x.at(-1)?.agent === "codex" ? "claude" : "codex", model: "" }])}>{t("agents.addFallback")}</Button>
        </div>
      )}
      {binding.role === "reviewer" && (
        <SelectField label={t("agents.strategyLabel")} hint={t("agents.strategyHint")} value={strategy} onChange={(e) => setStrategy(e.target.value as BindingStrategy)}>
          <option value="different-from-author">{t("agents.strategy_different")}</option>
          <option value="ordered">{t("agents.strategy_ordered")}</option>
        </SelectField>
      )}
    </FormDialog>
  );
}
