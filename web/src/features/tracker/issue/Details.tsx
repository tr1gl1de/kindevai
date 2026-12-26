import { useId, useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../../api/client";
import type { BoardColumn, IssueAssignee, IssueDetail, IssueLabel, IssuePriority, Me, TrackerSettings } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { Checkbox } from "../../../ui/Choice";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { ExternalLink } from "../../../ui/ExternalLink";
import { Tag } from "../../../ui/Tag";
import { errorMessage } from "../../../ui/errors";
import { SelectField, TextField } from "../../../ui/Field";
import { ErrorState, FormAlert } from "../../../ui/feedback";
import { FieldGroup } from "../../../ui/FieldGroup";
import { Menu } from "../../../ui/Menu";
import { useNotify } from "../../../ui/notify";
import { useUnsavedChanges } from "../../../ui/unsaved";
import { useMembers } from "../../projects/api";
import { columnTitle, safeColor } from "../board/BoardCard";
import { PRIORITIES } from "../board/model";
import { useCreateLabel, useLabels, useMoveToColumn, useSaveIssue } from "./api";
import { RepositoryField } from "../../tasks/RepositoryField";
import { EditConflict, estimateText, fieldValue, isArchived, parseEstimate, type IssueChanges } from "./model";

const MAX_LABELS = 20;
const MAX_NOTE = 1000;
/** Colours new labels take in turn; the project's label settings change them. */
const LABEL_COLORS = ["#2f6fb3", "#8a4fd1", "#b42335", "#2d7a4f", "#a05a00", "#6b6b5f"];

/**
 * Saves one field and says how it went. failed gets the text to show next to the field and, after a conflict, the card
 * as it is now; a field that keeps the user's draft passes now(), which puts the other value into that text.
 */
function useSaveField(issue: IssueDetail, now?: (card: IssueDetail) => string) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveIssue(issue);
  const message = (e: unknown) =>
    e instanceof EditConflict
      ? now
        ? t("issue.draftConflict", { value: now(e.theirs) || t("issue.ev_none") })
        : t("issue.fieldConflict")
      : isApiError(e, "conflict") ? t("issue.busyCard") : errorMessage(t, e);
  return {
    pending: save.isPending ? save.variables.changes : undefined,
    send: (changes: IssueChanges, done: { ok?: () => void; failed: (message: string, theirs?: IssueDetail) => void }, base = issue) =>
      save.mutate(
        { base, changes },
        {
          onSuccess: () => {
            notify(t("issue.saved"));
            done.ok?.();
          },
          onError: (e) => done.failed(message(e), e instanceof EditConflict ? e.theirs : undefined),
        },
      ),
  };
}

/**
 * The card's fields; each change is saved on its own. In a read-only archive (KIN-261) each field is text, except one
 * with an unsaved draft: what was typed before the project switched is not thrown away.
 */
export function Details({ issue, settings, me }: { issue: IssueDetail; settings: TrackerSettings; me: Me }) {
  const { t } = useTranslation();
  const column = settings.columns.find((c) => c.id === issue.columnId);
  return (
    <Card title={t("issue.details")} className="issue-details" flat>
      <ColumnField issue={issue} settings={settings} column={column} />
      {(column?.category === "blocked" || issue.blockedNote) && <BlockedNote issue={issue} />}
      <Priority issue={issue} />
      <Assignee issue={issue} me={me} />
      <Labels issue={issue} />
      <Estimate issue={issue} />
      <Repository issue={issue} />
      <Source issue={issue} />
    </Card>
  );
}

/** KIN-252: the YouTrack issue an imported card was made from. */
function Source({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  if (!issue.source?.href) return null;
  return (
    <Row label={t("trackerImport.source")}>
      <ExternalLink href={issue.source.href} className="tap-link">
        {issue.source.key}
      </ExternalLink>
    </Row>
  );
}

const Row = ({ label, children }: { label: string; children: ReactNode }) => (
  <div className="field">
    <p className="issue-field-label">{label}</p>
    {children}
  </div>
);

/** The column, changed from a menu: a select would move the card (and maybe start the agent) on every arrow key. */
function ColumnField({ issue, settings, column }: { issue: IssueDetail; settings: TrackerSettings; column?: BoardColumn }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const move = useMoveToColumn(issue);
  const [error, setError] = useState<string>();
  const [confirm, setConfirm] = useState<BoardColumn>();
  const go = (to: BoardColumn, cancelTask?: boolean) => {
    setError(undefined);
    move.mutate(
      { columnId: to.id, cancelTask },
      {
        onSuccess: () => notify(t("board.moved", { key: issue.key, column: columnTitle(t, to) })),
        onError: (e) => {
          if (isApiError(e, "active_task") && !cancelTask) return setConfirm(to);
          setError(
            isApiError(e, "conflict")
              ? t("issue.moveConflict", { key: issue.key })
              : isApiError(e, "active_task")
                ? t("issue.runActive")
                : errorMessage(t, e),
          );
        },
      },
    );
  };
  if (isArchived(issue)) return <Row label={t("issue.column")}>{column ? columnTitle(t, column) : "—"}</Row>;
  return (
    <Row label={t("issue.column")}>
      <div className="issue-column">
        <strong>{column ? columnTitle(t, column) : "—"}</strong>
        <Menu
          label={t("issue.moveMenu", { key: issue.key })}
          items={settings.columns
            .filter((c) => c.id !== issue.columnId)
            .map((c) => ({
              id: c.id,
              label: t(c.id === settings.autoRunColumnId && issue.assignee === "agent" && issue.canRun ? "issue.moveToColumnAuto" : "board.moveToColumn", {
                column: columnTitle(t, c),
              }),
              disabled: move.isPending,
              onSelect: () => go(c),
            }))}
        />
      </div>
      <FormAlert message={error} />
      {confirm && (
        <ConfirmDialog
          title={t("board.activeTaskTitle", { key: issue.key })}
          text={t("board.activeTaskText", { key: issue.key, column: columnTitle(t, confirm) })}
          confirmLabel={t("board.activeTaskConfirm")}
          cancelLabel={t("board.keepTask")}
          onCancel={() => setConfirm(undefined)}
          onConfirm={() => {
            setConfirm(undefined);
            go(confirm, true);
          }}
        />
      )}
    </Row>
  );
}

function Priority({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const save = useSaveField(issue);
  const [error, setError] = useState<string>();
  if (isArchived(issue)) return <Row label={t("board.priority")}>{t(`board.priority_${issue.priority}`)}</Row>;
  return (
    <SelectField
      label={t("board.priority")}
      value={save.pending?.priority ?? issue.priority}
      error={error}
      onChange={(e) => {
        setError(undefined);
        save.send({ priority: e.target.value as IssuePriority }, { failed: setError });
      }}
    >
      {PRIORITIES.map((p) => (
        <option key={p} value={p}>
          {t(`board.priority_${p}`)}
        </option>
      ))}
    </SelectField>
  );
}

/** KIN-325: where the agent starts. */
function Repository({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const save = useSaveField(issue);
  const [error, setError] = useState<string>();
  if (isArchived(issue)) return issue.repository ? <Row label={t("tasks.startRepository")}>{issue.repository}</Row> : null;
  return (
    <RepositoryField
      projectId={issue.projectId}
      value={save.pending?.repository ?? issue.repository ?? ""}
      saved
      error={error}
      onChange={(repository) => {
        setError(undefined);
        save.send({ repository }, { failed: setError });
      }}
    />
  );
}

function Assignee({ issue, me }: { issue: IssueDetail; me: Me }) {
  const { t } = useTranslation();
  const save = useSaveField(issue);
  const members = useMembers(issue.projectId, true);
  const [error, setError] = useState<string>();
  const current = issue.assignee ?? "";
  const listed = current === "" || current === "agent" || members.data?.some((m) => `user:${m.userId}` === current);
  if (isArchived(issue)) {
    const name = current === "agent" ? t("board.agent") : current ? issue.assigneeName || t("issue.someone") : t("board.unassigned");
    return <Row label={t("board.assignee")}>{name}</Row>;
  }
  return (
    <SelectField
      label={t("board.assignee")}
      value={save.pending?.assignee ?? current}
      error={error ?? (members.isError ? errorMessage(t, members.error) : undefined)}
      onChange={(e) => {
        setError(undefined);
        save.send({ assignee: e.target.value as IssueAssignee | "" }, { failed: setError });
      }}
    >
      <option value="">{t("board.unassigned")}</option>
      <option value="agent">{t("board.agent")}</option>
      {/* Someone who is not a member: the Owner, or a person who left the project (they stay assigned until changed). */}
      {!listed && <option value={current}>{issue.assigneeName || t("issue.someone")}</option>}
      {members.isSuccess && !members.data.some((m) => m.userId === me.id) && current !== `user:${me.id}` && (
        <option value={`user:${me.id}`}>{me.login}</option>
      )}
      {members.data?.map((m) => (
        <option key={m.userId} value={`user:${m.userId}`}>
          {m.login}
        </option>
      ))}
    </SelectField>
  );
}

/** A text field with its own Save, shown once it differs; the text stays after an error. */
function TextProperty({
  issue,
  label,
  hint,
  value,
  maxLength,
  change,
}: {
  issue: IssueDetail;
  label: string;
  hint: string;
  /** The card's value as text. */
  value: (card: IssueDetail) => string;
  maxLength: number;
  /** The change to send, or the reason the text is not valid. */
  change: (text: string) => IssueChanges | string;
}) {
  const { t } = useTranslation();
  const save = useSaveField(issue, value);
  // The edit and the card it started from; none = the field follows the card.
  const [draft, setDraft] = useState<{ text: string; base: IssueDetail }>();
  const [error, setError] = useState<string>();
  const input = useRef<HTMLInputElement>(null);
  const text = value(issue);
  const dirty = draft !== undefined && draft.text !== text;
  useUnsavedChanges(dirty);
  const refuse = (message: string) => {
    setError(message);
    input.current?.focus();
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!draft) return;
    const changes = change(draft.text);
    if (typeof changes === "string") return refuse(changes);
    setError(undefined);
    save.send(
      changes,
      {
        ok: () => {
          setDraft(undefined);
          input.current?.focus();
        },
        failed: (m, theirs) => {
          // After a conflict the next Save is a decision made knowing the other value.
          if (theirs) setDraft((d) => d && { ...d, base: theirs });
          refuse(m);
        },
      },
      draft.base,
    );
  };
  if (isArchived(issue) && !dirty) return <Row label={label}>{text || "—"}</Row>;
  return (
    <form className="issue-property" onSubmit={submit} noValidate>
      <TextField
        ref={input}
        label={label}
        hint={hint}
        value={draft?.text ?? text}
        maxLength={maxLength}
        error={error}
        autoComplete="off"
        // Back to the saved value: no edit, so the field follows the card again.
        onChange={(e) => setDraft(e.target.value === text ? undefined : { text: e.target.value, base: draft?.base ?? issue })}
      />
      {dirty && (
        <div className="actions issue-form-actions">
          <Button type="submit" size="sm" loading={!!save.pending} loadingText={t("issue.saving")}>
            {t("issue.save")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              setDraft(undefined);
              setError(undefined);
              input.current?.focus();
            }}
          >
            {t("issue.cancel")}
          </Button>
        </div>
      )}
    </form>
  );
}

function Estimate({ issue }: { issue: IssueDetail }) {
  const { t, i18n } = useTranslation();
  return (
    <TextProperty
      issue={issue}
      label={t("board.estimateLabel")}
      hint={t("issue.estimateHint")}
      value={(card) => estimateText(card.estimateMinutes, i18n.language)}
      maxLength={40}
      change={(text) => {
        const minutes = parseEstimate(text);
        return minutes === undefined ? t("issue.estimateInvalid") : { estimateMinutes: minutes ?? -1 };
      }}
    />
  );
}

function BlockedNote({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  return (
    <TextProperty
      issue={issue}
      label={t("issue.blockedNote")}
      hint={t("issue.blockedNoteHint")}
      value={(card) => card.blockedNote ?? ""}
      maxLength={MAX_NOTE}
      change={(text) => ({ blockedNote: text.trim() })}
    />
  );
}

function Labels({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const labels = useLabels(issue.projectId);
  const [editing, setEditing] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  if (editing && labels.data) {
    return (
      <LabelForm
        issue={issue}
        labels={labels.data}
        onClose={() => {
          setEditing(false);
          window.setTimeout(() => opener.current?.focus(), 0);
        }}
      />
    );
  }
  return (
    <Row label={t("board.labels")}>
      <LabelChips issue={issue} labels={labels.data} />
      {labels.isError && <ErrorState message={errorMessage(t, labels.error)} onRetry={() => void labels.refetch()} />}
      {!isArchived(issue) && (
        <Button ref={opener} size="sm" variant="ghost" disabled={!labels.data} onClick={() => setEditing(true)}>
          {t("issue.editLabels")}
        </Button>
      )}
    </Row>
  );
}

function LabelChips({ issue, labels }: { issue: IssueDetail; labels?: IssueLabel[] }) {
  const { t } = useTranslation();
  const shown = issue.labelIds.map((id) => labels?.find((l) => l.id === id)).filter((l) => l !== undefined);
  if (shown.length === 0) return <p className="muted">{t("issue.noLabels")}</p>;
  return (
    <ul className="plain-list tags issue-labels">
      {shown.map((l) => (
        <li key={l.id}>
          <Tag color={safeColor(l.color)}>{l.name}</Tag>
        </li>
      ))}
    </ul>
  );
}

function LabelForm({ issue, labels, onClose }: { issue: IssueDetail; labels: IssueLabel[]; onClose: () => void }) {
  const { t } = useTranslation();
  const names = (card: IssueDetail) => labels.filter((l) => card.labelIds.includes(l.id)).map((l) => l.name).join(", ");
  const save = useSaveField(issue, names);
  const create = useCreateLabel(issue.projectId);
  const [base, setBase] = useState(issue);
  const [picked, setPicked] = useState(issue.labelIds);
  const [name, setName] = useState("");
  const [nameError, setNameError] = useState<string>();
  const [error, setError] = useState<string>();
  const group = useRef<HTMLFieldSetElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const formId = useId();
  useLayoutEffect(() => (group.current?.querySelector("input") ?? input.current)?.focus(), []);
  useUnsavedChanges(fieldValue({ ...issue, labelIds: picked }, "labelIds") !== fieldValue(base, "labelIds") || name.trim() !== "");
  const toggle = (id: string, on: boolean) => setPicked((p) => (on ? [...p, id] : p.filter((x) => x !== id)));

  const add = () => {
    const text = name.trim();
    const refuse = (m: string) => {
      setNameError(m);
      input.current?.focus();
    };
    if (!text) return refuse(t("issue.labelInvalid"));
    const known = labels.find((l) => l.name.toLowerCase() === text.toLowerCase());
    const take = (id: string) => {
      setNameError(undefined);
      setName("");
      setPicked((p) => (p.includes(id) ? p : [...p, id]));
      input.current?.focus();
    };
    if (known) return take(known.id);
    create.mutate(
      { name: text, color: LABEL_COLORS[labels.length % LABEL_COLORS.length] ?? "#6b6b5f" },
      {
        onSuccess: (l) => take(l.id),
        onError: (e) =>
          refuse(
            isApiError(e) && e.status === 409
              ? t("issue.labelDuplicate")
              : isApiError(e, "validation")
                ? t("issue.labelInvalid")
                : errorMessage(t, e),
          ),
      },
    );
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (picked.length > MAX_LABELS) return setError(t("issue.tooManyLabels"));
    setError(undefined);
    save.send(
      { labelIds: picked },
      {
        ok: onClose,
        failed: (m, theirs) => {
          if (theirs) setBase(theirs);
          setError(m);
        },
      },
      base,
    );
  };
  return (
    <div className="issue-labels-form">
      <FormAlert message={error} />
      <form id={formId} onSubmit={submit}>
        <FieldGroup ref={group} legend={t("issue.labelsLegend")}>
          {labels.length === 0 && <p className="muted">{t("issue.labelsNone")}</p>}
          {labels.map((l) => (
            <Checkbox key={l.id} checked={picked.includes(l.id)} onCheckedChange={(on) => toggle(l.id, on)}>
              <Tag color={safeColor(l.color)}>{l.name}</Tag>
            </Checkbox>
          ))}
        </FieldGroup>
      </form>
      <form
        className="issue-property"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          add();
        }}
      >
        <TextField ref={input} label={t("issue.newLabel")} value={name} maxLength={40} error={nameError} autoComplete="off" onChange={(e) => setName(e.target.value)} />
        <Button type="submit" size="sm" loading={create.isPending}>
          {t("issue.addLabel")}
        </Button>
      </form>
      <div className="actions issue-form-actions">
        <Button type="submit" form={formId} variant="primary" size="sm" loading={!!save.pending} loadingText={t("issue.saving")}>
          {t("issue.save")}
        </Button>
        <Button variant="ghost" size="sm" onClick={onClose}>
          {t("issue.cancel")}
        </Button>
      </div>
    </div>
  );
}
