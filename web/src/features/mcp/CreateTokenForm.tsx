import { useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError, isStepUpCancelled } from "../../api/client";
import { Button } from "../../ui/Button";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { Disclosure } from "../../ui/Disclosure";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { SelectField, TextField } from "../../ui/Field";
import { FieldGroup } from "../../ui/FieldGroup";
import { useFieldErrors } from "../../ui/form";
import { useProjects } from "../projects/api";
import { useCreateMcpToken, type CreatedMcpToken } from "./api";

const MAX_NAME = 64;
const MAX_PROJECTS = 50;
const EXPIRY = [30, 90, 365, 0] as const;
const FIELDS = ["name", "projects"] as const;

/** A name, and everything else folded away with its usual value: one press makes a token. */
export function CreateTokenForm({ onCreated, nameRef }: {
  onCreated: (created: CreatedMcpToken) => void;
  nameRef: (el: HTMLInputElement | null) => void;
}) {
  const { t } = useTranslation();
  const create = useCreateMcpToken();
  const projects = useProjects();
  const [name, setName] = useState<string>(() => t("mcp.create.defaultName"));
  const [days, setDays] = useState(90);
  const [readOnly, setReadOnly] = useState(false);
  const [all, setAll] = useState(true);
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const fields = useFieldErrors(FIELDS);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (sending.current) return;
    setError(undefined);
    const trimmed = name.trim();
    const errors = {
      name: !trimmed ? t("mcp.create.nameRequired") : [...trimmed].length > MAX_NAME ? t("mcp.create.nameTooLong") : undefined,
      projects: all ? undefined : chosen.size === 0 ? t("mcp.create.noProject") : chosen.size > MAX_PROJECTS ? t("mcp.create.tooManyProjects") : undefined,
    };
    fields.show(errors);
    if (errors.name || errors.projects) return;
    sending.current = true;
    setBusy(true);
    try {
      onCreated(await create({
        name: trimmed,
        mode: readOnly ? "read" : "act",
        allProjects: all,
        ...(all ? {} : { projectIds: [...chosen] }),
        expiresInDays: days,
      }));
    } catch (err) {
      if (isApiError(err, "token_limit")) setError(t("mcp.create.limit"));
      else if (isApiError(err, "validation") && err.field === "name") fields.show({ name: t("mcp.create.nameInvalid") });
      else if (isApiError(err, "validation") && err.field === "projectIds") fields.show({ projects: t("mcp.create.projectGone") });
      else if (!isStepUpCancelled(err)) setError(errorMessage(t, err));
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  // Folded settings open by themselves when one of them is wrong.
  const bad = !!fields.errors.projects;
  return (
    <form className="mcp-create" noValidate onSubmit={(e) => void submit(e)}>
      <FormAlert message={error} />
      <TextField
        label={t("mcp.create.name")}
        hint={t("mcp.create.nameHint")}
        error={fields.errors.name}
        value={name}
        maxLength={MAX_NAME}
        ref={(el) => {
          fields.register("name")(el);
          nameRef(el);
        }}
        onChange={(e) => {
          setName(e.target.value);
          fields.clear("name");
        }}
      />
      <Disclosure title={t("mcp.create.customize")} reveal={bad}>
        <SelectField label={t("mcp.create.expires")} measure="short" value={days} onChange={(e) => setDays(Number(e.target.value))}>
          {EXPIRY.map((d) => (
            <option key={d} value={d}>
              {d === 0 ? t("mcp.create.never") : t("mcp.create.days", { count: d })}
            </option>
          ))}
        </SelectField>
        <Checkbox checked={readOnly} onCheckedChange={setReadOnly} hint={t("mcp.create.readOnlyHint")}>
          {t("mcp.create.readOnly")}
        </Checkbox>
        <RadioGroup legend={t("mcp.create.projects")} value={all ? "all" : "some"} onValueChange={(v) => { setAll(v === "all"); fields.clear("projects"); }}>
          <Radio value="all">{t("mcp.create.allProjects")}</Radio>
          <Radio value="some">{t("mcp.create.someProjects")}</Radio>
        </RadioGroup>
        {!all && (
          <FieldGroup legend={t("mcp.create.chooseProjects")} error={fields.errors.projects} ref={fields.register("projects")}>
            {projects.data?.map((p) => (
              <Checkbox
                key={p.id}
                checked={chosen.has(p.id)}
                onCheckedChange={(on) => {
                  const next = new Set(chosen);
                  if (on) next.add(p.id);
                  else next.delete(p.id);
                  setChosen(next);
                  fields.clear("projects");
                }}
              >
                {p.name}
              </Checkbox>
            ))}
            {projects.data?.length === 0 && <p className="muted">{t("mcp.create.noProjects")}</p>}
          </FieldGroup>
        )}
      </Disclosure>
      {!readOnly && <p className="field-hint">{t("mcp.create.actsNote")}</p>}
      <div className="form-actions">
        <Button type="submit" variant="primary" loading={busy} loadingText={t("form.submitting")}>
          {t("mcp.create.submit")}
        </Button>
      </div>
    </form>
  );
}
