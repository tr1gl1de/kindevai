import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { IssueDetail } from "../../../api/types";
import { isApiError } from "../../../api/client";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { Segmented } from "../../../ui/Segmented";
import { errorMessage } from "../../../ui/errors";
import { TextAreaField, TextField } from "../../../ui/Field";
import { FormAlert } from "../../../ui/feedback";
import { useNotify } from "../../../ui/notify";
import { useUnsavedChanges } from "../../../ui/unsaved";
import { Markdown } from "../../../ui/Markdown";
import { digest } from "../../request/digest";
import { DraftNotice } from "../../request/DraftNotice";
import { LeftDrafts } from "../../request/LeftDrafts";
import { readText } from "../../request/textDrafts";
import { useDraft } from "../../request/useDraft";
import { useSaveIssue } from "./api";
import { EditConflict, isArchived, type IssueChanges } from "./model";

const MAX_TITLE = 200;
const MAX_DESCRIPTION_KB = 64;

/** The size the server counts: UTF-8 bytes. */
export const tooBig = (text: string, kb: number) => new TextEncoder().encode(text).length > kb * 1024;

/** The card's description (Markdown, rendered without raw HTML or images) and the form that edits it with the title. */
export function IssueText({ issue, me }: { issue: IssueDetail; me: string }) {
  const { t } = useTranslation();
  const under = `${me}/card/${issue.key}`;
  // KIN-609: an edit that was not saved is open again after a reload, and leaves the focus where it is.
  const [restored, setRestored] = useState(() => !isArchived(issue)
    && !!(readText(`${under}/title`) || readText(`${under}/description`) || readText(emptiedPlace(me, issue.key))));
  const [editing, setEditing] = useState(restored);
  const opener = useRef<HTMLButtonElement>(null);
  const back = useRef(false);
  useLayoutEffect(() => {
    if (editing || !back.current) return;
    back.current = false;
    opener.current?.focus();
  }, [editing]);
  const close = () => {
    back.current = true;
    setRestored(false);
    setEditing(false);
  };
  return (
    <Card
      className="issue-text"
      title={t("issue.description")}
      flat
      actions={
        !editing && !isArchived(issue) && (
          <Button ref={opener} variant="ghost" size="sm" onClick={() => setEditing(true)}>
            {t("issue.edit")}
          </Button>
        )
      }
    >
      {/* Archived under the editor: it goes, and what was typed is offered below, once. */}
      {editing && !isArchived(issue) ? (
        <Editor issue={issue} under={under} emptied={emptiedPlace(me, issue.key)} restored={restored} onClose={close} />
      ) : issue.description.trim() ? (
        <Markdown breaks text={issue.description} />
      ) : (
        <p className="muted">{t("issue.noDescription")}</p>
      )}
      {isArchived(issue) && <LeftDrafts under={under} />}
    </Card>
  );
}

/** An emptied description has no words to keep: this says that it was emptied. Apart from `card/`, so it is never shown. */
const emptiedPlace = (me: string, key: string) => `${me}/card-emptied/${key}`;

/** Whether words kept for a field were written over another text than the card has now (and would replace it unseen). */
const writtenOverOther = (place: string, current: string) => {
  const kept = readText(place);
  return !!kept?.text && kept.text !== current && kept.base !== digest(current);
};

type Conflict = { theirs: IssueDetail; title: boolean; description: boolean };

function Editor({ issue, under, emptied, restored, onClose }: { issue: IssueDetail; under: string; emptied: string; restored: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const save = useSaveIssue(issue);
  // The card as it was when the edit began: a poll may bring newer versions meanwhile.
  const [base, setBase] = useState(issue);
  const titleDraft = useDraft(`${under}/title`, undefined, digest(base.title));
  const textDraft = useDraft(`${under}/description`, undefined, digest(base.description));
  const emptiedDraft = useDraft(emptied, undefined, digest(base.description));
  const [title, setTitle] = useState(() => titleDraft.text || issue.title);
  const [text, setText] = useState(() => (emptiedDraft.text ? "" : textDraft.text || issue.description));
  const changeTitle = (next: string) => {
    setTitle(next);
    titleDraft.setText(next === base.title ? "" : next);
  };
  const changeText = (next: string) => {
    setText(next);
    emptiedDraft.setText(next === "" && base.description !== "" ? "emptied" : "");
    textDraft.setText(next === base.description ? "" : next);
  };
  const forget = () => {
    titleDraft.discard();
    textDraft.discard();
    emptiedDraft.discard();
  };
  const close = () => {
    forget();
    onClose();
  };
  const [preview, setPreview] = useState(false);
  const [errors, setErrors] = useState<{ title?: string; text?: string; form?: string }>({});
  const [conflict, setConflict] = useState<Conflict | undefined>(() => {
    const atStart = { theirs: issue, title: writtenOverOther(`${under}/title`, issue.title), description: writtenOverOther(`${under}/description`, issue.description) || (!!issue.description && writtenOverOther(emptied, issue.description)) };
    return atStart.title || atStart.description ? atStart : undefined;
  });
  const titleRef = useRef<HTMLInputElement>(null);
  const textRef = useRef<HTMLTextAreaElement>(null);
  const conflictRef = useRef<HTMLDivElement>(null);
  // Leaving the page loses nothing that is kept; what is not (a secret, too long) is asked about as before.
  const titleUnkept = title !== base.title && (title === "" || titleDraft.unsaved);
  const textUnkept = text !== base.description && (text === "" ? !emptiedDraft.text || emptiedDraft.unsaved : textDraft.unsaved);
  useUnsavedChanges(titleUnkept || textUnkept);
  useLayoutEffect(() => {
    if (!restored) titleRef.current?.focus();
  }, [restored]);
  const [first] = useState(conflict);
  useLayoutEffect(() => {
    if (conflict && !(restored && conflict === first)) conflictRef.current?.focus();
  }, [conflict, restored, first]);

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
    if (Object.keys(changes).length === 0) return close();
    // Not the callbacks of mutate(): those are dropped when the editor goes while the save is on its way.
    save.mutateAsync({ base: from, changes }).then(
      () => {
        notify(t("issue.saved"));
        close();
      },
      (e: unknown) => {
        if (e instanceof EditConflict) setConflict({ theirs: e.theirs, title: e.theirs.title !== from.title, description: e.theirs.description !== from.description });
        else setErrors({ form: isApiError(e, "conflict") ? t("issue.busyCard") : errorMessage(t, e) });
      },
    );
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    // Enter in the title submits too: while the other text is shown, only the two buttons under it decide.
    if (conflict) return conflictRef.current?.focus();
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
          {conflict.title && (
            <>
              <p className="issue-conflict-label">{t("issue.conflictTheirTitle")}</p>
              <p className="issue-theirs">{conflict.theirs.title}</p>
            </>
          )}
          {conflict.description && (
            // The source, not the rendered text: what the user compares (and copies from) with the form below.
            <TextAreaField label={t("issue.conflictTheirDescription")} value={conflict.theirs.description} readOnly rows={6} measure="full" />
          )}
          <div className="actions issue-form-actions">
            <Button
              loading={save.isPending}
              loadingText={t("issue.saving")}
              onClick={() => {
                setConflict(undefined);
                setBase(conflict.theirs); // the user has seen this version; a still newer one conflicts again
                send(conflict.theirs);
              }}
            >
              {t("issue.conflictMine")}
            </Button>
            <Button variant="ghost" onClick={close}>
              {t("issue.conflictTheirs")}
            </Button>
          </div>
        </div>
      )}
      <FormAlert message={errors.form} />
      <DraftNotice
        draft={{
          restored: titleDraft.restored || textDraft.restored || emptiedDraft.restored,
          secret: titleDraft.secret || textDraft.secret,
          tooLong: textDraft.tooLong,
          unsaved: titleDraft.unsaved || textDraft.unsaved || emptiedDraft.unsaved,
          discard: () => {
            forget();
            setTitle(issue.title);
            setText(issue.description);
            setBase(issue);
            setConflict(undefined);
          },
        }}
        onDiscard={() => titleRef.current?.focus()}
      />
      <TextField
        ref={titleRef}
        label={t("issue.titleLabel")}
        value={title}
        maxLength={MAX_TITLE}
        error={errors.title}
        autoComplete="off"
        measure="full"
        onChange={(e) => changeTitle(e.target.value)}
      />
      <Segmented
        label={t("issue.view")}
        value={preview}
        onChange={setPreview}
        options={[false, true].map((p) => ({ value: p, label: t(p ? "issue.preview" : "issue.write") }))}
      />
      {preview ? (
        <section className="issue-preview" aria-label={t("issue.preview")}>
          {text.trim() ? <Markdown breaks text={text} /> : <p className="muted">{t("issue.previewEmpty")}</p>}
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
          onChange={(e) => changeText(e.target.value)}
        />
      )}
      <div className="actions issue-form-actions">
        {!conflict && (
          <Button type="submit" variant="primary" loading={save.isPending} loadingText={t("issue.saving")}>
            {t("issue.save")}
          </Button>
        )}
        {!conflict && (
          <Button variant="ghost" onClick={close}>
            {t("issue.cancel")}
          </Button>
        )}
      </div>
    </form>
  );
}
