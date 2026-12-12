import { useId, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { IssueDetail } from "../../../api/types";
import { isApiError } from "../../../api/client";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { errorMessage } from "../../../ui/errors";
import { TextAreaField, TextField } from "../../../ui/Field";
import { FormAlert } from "../../../ui/feedback";
import { useNotify } from "../../../ui/notify";
import { useUnsavedChanges } from "../../../ui/unsaved";
import { MarkdownView } from "../../artifacts/markdown";
import "../../artifacts/artifacts.css";
import { useSaveIssue } from "./api";
import { EditConflict, type IssueChanges } from "./model";

const MAX_TITLE = 200;
const MAX_DESCRIPTION_KB = 64;

/** The size the server counts: UTF-8 bytes. */
export const tooBig = (text: string, kb: number) => new TextEncoder().encode(text).length > kb * 1024;

/** The card's description (Markdown, rendered without raw HTML or images) and the form that edits it with the title. */
export function IssueText({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const [editing, setEditing] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  const back = useRef(false);
  useLayoutEffect(() => {
    if (editing || !back.current) return;
    back.current = false;
    opener.current?.focus();
  }, [editing]);
  const close = () => {
    back.current = true;
    setEditing(false);
  };
  return (
    <Card
      className="issue-text"
      title={t("issue.description")}
      actions={
        !editing && (
          <Button ref={opener} variant="ghost" size="sm" onClick={() => setEditing(true)}>
            {t("issue.edit")}
          </Button>
        )
      }
    >
      {editing ? (
        <Editor issue={issue} onClose={close} />
      ) : issue.description.trim() ? (
        <MarkdownView text={issue.description} />
      ) : (
        <p className="muted">{t("issue.noDescription")}</p>
      )}
    </Card>
  );
}

function Editor({ issue, onClose }: { issue: IssueDetail; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveIssue(issue);
  // The card as it was when the edit began: a poll may bring newer versions meanwhile.
  const [base, setBase] = useState(issue);
  const [title, setTitle] = useState(issue.title);
  const [text, setText] = useState(issue.description);
  const [preview, setPreview] = useState(false);
  const [errors, setErrors] = useState<{ title?: string; text?: string; form?: string }>({});
  const [conflict, setConflict] = useState<IssueDetail>();
  const titleRef = useRef<HTMLInputElement>(null);
  const textRef = useRef<HTMLTextAreaElement>(null);
  const conflictRef = useRef<HTMLDivElement>(null);
  const group = useId();
  const dirty = title !== base.title || text !== base.description;
  useUnsavedChanges(dirty);
  useLayoutEffect(() => titleRef.current?.focus(), []);
  useLayoutEffect(() => {
    if (conflict) conflictRef.current?.focus();
  }, [conflict]);

  const send = (from: IssueDetail) => {
    const name = title.trim();
    const found = {
      title: name ? undefined : t("issue.titleRequired"),
      text: tooBig(text, MAX_DESCRIPTION_KB) ? t("issue.tooLong", { limit: MAX_DESCRIPTION_KB }) : undefined,
    };
    setErrors(found);
    if (found.title) return titleRef.current?.focus();
    if (found.text) {
      setPreview(false);
      return window.setTimeout(() => textRef.current?.focus(), 0);
    }
    const changes: IssueChanges = {};
    if (name !== from.title) changes.title = name;
    if (text !== from.description) changes.description = text;
    if (Object.keys(changes).length === 0) return onClose();
    save.mutate(
      { base: from, changes },
      {
        onSuccess: () => {
          notify(t("issue.saved"));
          onClose();
        },
        onError: (e) => {
          if (e instanceof EditConflict) setConflict(e.theirs);
          else setErrors({ form: isApiError(e, "conflict") ? t("issue.busyCard") : errorMessage(t, e) });
        },
      },
    );
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    send(base);
  };

  return (
    <form className="issue-editor" onSubmit={submit} noValidate aria-label={t("issue.edit")}>
      {conflict && (
        <div className="issue-conflict">
          <div ref={conflictRef} tabIndex={-1} role="alert">
            <p>
              <strong>{t("issue.conflictTitle")}</strong>
            </p>
            <p>{t("issue.conflictText")}</p>
          </div>
          {conflict.title !== base.title && (
            <>
              <p className="issue-conflict-label">{t("issue.conflictTheirTitle")}</p>
              <p className="issue-theirs">{conflict.title}</p>
            </>
          )}
          {conflict.description !== base.description && (
            // The source, not the rendered text: what the user compares (and copies from) with the form below.
            <TextAreaField label={t("issue.conflictTheirDescription")} value={conflict.description} readOnly rows={6} measure="full" />
          )}
          <div className="issue-form-actions">
            <Button
              loading={save.isPending}
              loadingText={t("issue.saving")}
              onClick={() => {
                setConflict(undefined);
                setBase(conflict); // the user has seen this version; a still newer one conflicts again
                send(conflict);
              }}
            >
              {t("issue.conflictMine")}
            </Button>
            <Button variant="ghost" onClick={onClose}>
              {t("issue.conflictTheirs")}
            </Button>
          </div>
        </div>
      )}
      <FormAlert message={errors.form} />
      <TextField
        ref={titleRef}
        label={t("issue.titleLabel")}
        value={title}
        maxLength={MAX_TITLE}
        error={errors.title}
        autoComplete="off"
        measure="full"
        onChange={(e) => setTitle(e.target.value)}
      />
      <fieldset className="segmented">
        <legend>{t("issue.view")}</legend>
        {[false, true].map((p) => (
          <label key={String(p)}>
            <input type="radio" name={group} checked={preview === p} onChange={() => setPreview(p)} />
            {t(p ? "issue.preview" : "issue.write")}
          </label>
        ))}
      </fieldset>
      {preview ? (
        <section className="issue-preview" aria-label={t("issue.preview")}>
          {text.trim() ? <MarkdownView text={text} /> : <p className="muted">{t("issue.previewEmpty")}</p>}
        </section>
      ) : (
        <TextAreaField
          ref={textRef}
          label={t("issue.descriptionLabel")}
          hint={t("issue.descriptionHint")}
          value={text}
          rows={12}
          error={errors.text}
          measure="full"
          onChange={(e) => setText(e.target.value)}
        />
      )}
      <div className="issue-form-actions">
        {!conflict && (
          <Button type="submit" variant="primary" loading={save.isPending} loadingText={t("issue.saving")}>
            {t("issue.save")}
          </Button>
        )}
        {!conflict && (
          <Button variant="ghost" onClick={onClose}>
            {t("issue.cancel")}
          </Button>
        )}
      </div>
    </form>
  );
}
