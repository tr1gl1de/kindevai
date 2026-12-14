import { useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { IssueComment, IssueDetail, Me } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { errorMessage } from "../../../ui/errors";
import { TextAreaField } from "../../../ui/Field";
import { ErrorState, FormAlert } from "../../../ui/feedback";
import { Menu } from "../../../ui/Menu";
import { useNotify } from "../../../ui/notify";
import { RelativeTime } from "../../../ui/RelativeTime";
import { Skeleton } from "../../../ui/Skeleton";
import { useUnsavedChanges } from "../../../ui/unsaved";
import { MarkdownView } from "../../artifacts/markdown";
import { useChangeComment, useComments } from "./api";
import { tooBig } from "./IssueText";
import { isArchived } from "./model";

const MAX_COMMENT_KB = 16;

/** People's and the agent's comments, oldest first, and the form that adds one. */
export function Comments({ issue, me }: { issue: IssueDetail; me: Me }) {
  const { t } = useTranslation();
  const comments = useComments(issue.key);
  const all = comments.data?.pages.flat() ?? [];
  return (
    <Card title={t("issue.comments")} className="issue-comments">
      {comments.isPending && <Skeleton variant="text" />}
      {comments.isError && <ErrorState message={errorMessage(t, comments.error)} onRetry={() => void comments.refetch()} />}
      {comments.isSuccess && all.length === 0 && <p className="muted">{t("issue.noComments")}</p>}
      {all.length > 0 && (
        <ol className="plain-list">
          {all.map((c) => (
            <Comment key={c.id} c={c} issue={issue} me={me} />
          ))}
        </ol>
      )}
      {comments.hasNextPage && (
        <Button loading={comments.isFetchingNextPage} onClick={() => void comments.fetchNextPage()}>
          {t("issue.moreComments")}
        </Button>
      )}
      <CommentForm issueKey={issue.key} archived={isArchived(issue)} />
    </Card>
  );
}

function Comment({ c, issue, me }: { c: IssueComment; issue: IssueDetail; me: Me }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const change = useChangeComment(issue.key);
  const [mode, setMode] = useState<"edit" | "delete">();
  const [error, setError] = useState<string>();
  const item = useRef<HTMLLIElement>(null);
  const name = c.authorKind === "agent" ? t("issue.agent") : c.authorKind === "system" ? t("issue.system") : c.authorName || t("issue.someone");
  const own = c.authorKind === "user" && c.authorId === me.id && !isArchived(issue);
  const focusItem = () => item.current?.focus();
  return (
    <li ref={item} tabIndex={-1} className="issue-comment" data-author={c.authorKind} aria-label={t("issue.commentBy", { name })}>
      <div className="row issue-comment-head touch-links">
        {c.authorKind === "agent" ? <Badge tone="info">{name}</Badge> : <strong>{name}</strong>}
        <span className="muted small">
          <RelativeTime iso={c.createdAt} />
          {c.editedAt && !c.deleted && ` · ${t("issue.commentEdited")}`}
        </span>
        {c.taskId && <Link to={`/tasks/${encodeURIComponent(c.taskId)}`}>{t("issue.openTask")}</Link>}
        {!c.deleted && mode !== "edit" && (own || issue.canManage) && (
          <Menu
            label={t("issue.commentActions", { name })}
            items={[
              ...(own ? [{ id: "edit", label: t("issue.commentEdit"), onSelect: () => setMode("edit") }] : []),
              { id: "delete", label: t("issue.commentDelete"), danger: true, onSelect: () => setMode("delete") },
            ]}
          />
        )}
      </div>
      {c.deleted ? (
        <p className="muted">{t("issue.commentDeleted")}</p>
      ) : mode === "edit" ? (
        <CommentForm
          issueKey={issue.key}
          comment={c}
          onClose={() => {
            setMode(undefined);
            focusItem();
          }}
        />
      ) : (
        <MarkdownView text={c.body} />
      )}
      {mode === "delete" && (
        <ConfirmDialog
          title={t("issue.commentDeleteTitle", { name })}
          text={t("issue.commentDeleteText")}
          confirmLabel={t("issue.commentDelete")}
          cancelLabel={t("issue.commentKeep")}
          busy={change.isPending}
          onCancel={() => {
            setMode(undefined);
            setError(undefined);
          }}
          onConfirm={() =>
            change.mutate(
              { id: c.id },
              {
                onSuccess: () => {
                  setMode(undefined);
                  notify(t("issue.commentDeleted"));
                  window.setTimeout(focusItem, 0);
                },
                onError: (e) => setError(errorMessage(t, e)),
              },
            )
          }
        >
          {error && <FormAlert message={error} />}
        </ConfirmDialog>
      )}
    </li>
  );
}

/**
 * Adds a comment, or edits the given one; what was typed stays until the server has it. A card archived meanwhile
 * takes no new comment, but a text already typed is not thrown away.
 */
function CommentForm({ issueKey, comment, archived, onClose }: { issueKey: string; comment?: IssueComment; archived?: boolean; onClose?: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const change = useChangeComment(issueKey);
  const [text, setText] = useState(comment?.body ?? "");
  const [error, setError] = useState<string>();
  const input = useRef<HTMLTextAreaElement>(null);
  const editing = comment !== undefined;
  useLayoutEffect(() => {
    if (editing) input.current?.focus();
  }, [editing]);
  useUnsavedChanges(text !== (comment?.body ?? ""));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const refuse = (message: string) => {
      setError(message);
      input.current?.focus();
    };
    const body = text.trim();
    if (!body) return refuse(t("issue.commentRequired"));
    if (tooBig(body, MAX_COMMENT_KB)) return refuse(t("issue.tooLong", { limit: MAX_COMMENT_KB }));
    setError(undefined);
    change.mutate(
      { id: comment?.id, body },
      {
        onSuccess: () => {
          notify(t(comment ? "issue.saved" : "issue.commentSent"));
          if (comment) return onClose?.();
          setText("");
          input.current?.focus();
        },
        onError: (err) => refuse(isApiError(err, "validation") && err.detail === "too_many_comments" ? t("issue.commentLimit") : errorMessage(t, err)),
      },
    );
  };
  if (archived && !text) return null;
  return (
    <form className="issue-comment-form" onSubmit={submit} noValidate>
      <TextAreaField
        ref={input}
        label={t(comment ? "issue.commentEditLabel" : "issue.commentLabel")}
        hint={t("issue.commentHint")}
        value={text}
        error={error}
        rows={4}
        measure="full"
        onChange={(e) => setText(e.target.value)}
      />
      <div className="actions issue-form-actions">
        <Button type="submit" loading={change.isPending} loadingText={t(comment ? "issue.saving" : "issue.commentSending")}>
          {t(comment ? "issue.save" : "issue.commentSend")}
        </Button>
        {comment && (
          <Button variant="ghost" onClick={onClose}>
            {t("issue.cancel")}
          </Button>
        )}
      </div>
    </form>
  );
}
