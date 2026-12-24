import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { IssueComment, IssueDetail, Me } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { errorMessage, useShownData } from "../../../ui/errors";
import { TextAreaField } from "../../../ui/Field";
import { ErrorState, FormAlert } from "../../../ui/feedback";
import { Menu } from "../../../ui/Menu";
import { useNotify } from "../../../ui/notify";
import { RelativeTime } from "../../../ui/RelativeTime";
import { Skeleton } from "../../../ui/Skeleton";
import { useUnsavedChanges } from "../../../ui/unsaved";
import { Markdown } from "../../../ui/Markdown";
import { digest } from "../../request/digest";
import { DraftNotice } from "../../request/DraftNotice";
import { LeftDrafts } from "../../request/LeftDrafts";
import { readText } from "../../request/textDrafts";
import { useDraft } from "../../request/useDraft";
import { useChangeComment, useComments } from "./api";
import { tooBig } from "./IssueText";
import { isArchived } from "./model";

const MAX_COMMENT_KB = 16;

/** People's and the agent's comments, oldest first, and the form that adds one. */
export function Comments({ issue, me }: { issue: IssueDetail; me: Me }) {
  const { t } = useTranslation();
  const comments = useComments(issue.key);
  // KIN-574: what was read stays through a failed read, and the app says it may be old; a failed further page is said here.
  const all = useShownData({ ...comments, notApplied: comments.isFetchNextPageError })?.pages.flat() ?? [];
  return (
    <Card title={t("issue.comments")} className="issue-comments">
      {comments.isPending && <Skeleton variant="text" />}
      {comments.isError && !comments.data && <ErrorState message={errorMessage(t, comments.error)} onRetry={() => void comments.refetch()} />}
      {comments.isSuccess && all.length === 0 && <p className="muted">{t("issue.noComments")}</p>}
      {all.length > 0 && (
        <ol className="plain-list">
          {all.map((c) => (
            <Comment key={c.id} c={c} issue={issue} me={me} />
          ))}
        </ol>
      )}
      {comments.isFetchNextPageError && <ErrorState message={errorMessage(t, comments.error)} onRetry={() => void comments.fetchNextPage()} />}
      {comments.hasNextPage && (
        <Button loading={comments.isFetchingNextPage} onClick={() => void comments.fetchNextPage()}>
          {t("issue.moreComments")}
        </Button>
      )}
      <CommentForm me={me.id} issueKey={issue.key} archived={isArchived(issue)} comments={all} />
    </Card>
  );
}

function Comment({ c, issue, me }: { c: IssueComment; issue: IssueDetail; me: Me }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const change = useChangeComment(issue.key);
  const own = c.authorKind === "user" && c.authorId === me.id && !isArchived(issue);
  // KIN-609: an edit that was not saved is open again after a reload.
  const [mode, setMode] = useState<"edit" | "delete" | undefined>(() => {
    const kept = readText(commentPlace(me.id, issue.key, c.id))?.text;
    // An edit the server already has (its answer was lost) is not one any more.
    return own && !c.deleted && kept && kept.trim() !== c.body.trim() ? "edit" : undefined;
  });
  const [error, setError] = useState<string>();
  const item = useRef<HTMLLIElement>(null);
  const name = c.authorKind === "agent" ? t("issue.agent") : c.authorKind === "system" ? t("issue.system") : c.authorName || t("issue.someone");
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
      ) : mode === "edit" && own ? (
        <CommentForm
          me={me.id}
          issueKey={issue.key}
          comment={c}
          onClose={() => {
            setMode(undefined);
            focusItem();
          }}
        />
      ) : (
        <Markdown breaks text={c.body} />
      )}
      {(c.deleted || !own) && <LeftDrafts under={commentPlace(me.id, issue.key, c.id)} />}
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

const commentPlace = (me: string, issueKey: string, id?: string) => `${me}/comment/${issueKey}${id ? `/edit/${id}` : "/new"}`;

/**
 * Adds a comment, or edits the given one; what was typed stays until the server has it, over a reload too (KIN-609). A card
 * archived meanwhile takes no new comment, but a text already typed is not thrown away.
 */
function CommentForm({ me, issueKey, comment, archived, comments, onClose }: {
  me: string; issueKey: string; comment?: IssueComment; archived?: boolean; comments?: IssueComment[]; onClose?: () => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const change = useChangeComment(issueKey);
  const place = commentPlace(me, issueKey, comment?.id);
  // What the edit was begun over: a newer text from elsewhere is shown before it is replaced.
  const [opened] = useState(() => (comment ? digest(comment.body) : undefined));
  // A new comment keeps when it was begun: an own one with its words that came later is it (the answer was lost).
  const draft = useDraft(place, undefined, comment ? opened : () => String(Date.now()));
  const [edited, setEdited] = useState(() => draft.text || comment?.body || "");
  const [restored] = useState(() => draft.text !== "");
  const text = comment ? edited : draft.text;
  const setText = (next: string) => {
    if (comment) setEdited(next);
    draft.setText(comment && next === comment.body ? "" : next);
  };
  const stale = !!comment && draft.text !== "" && draft.text !== comment.body && !change.isPending && !change.isSuccess
    && (readText(place)?.base ?? opened) !== digest(comment.body);
  const words = draft.text.trim();
  const since = comment ? 0 : Number(readText(place)?.base);
  // The server's time is in whole seconds or finer; a second of slack covers the former.
  const arrived = !!words && !!comments?.some((c) => comment === undefined && c.authorKind === "user" && c.authorId === me
    && !c.deleted && c.body.trim() === words && Date.parse(c.createdAt) + 1000 >= since);
  const settled = arrived || (!!comment && words !== "" && words === comment.body.trim() && edited === draft.text && restored);
  // Discarding empties the words, so it is settled no more: once.
  useEffect(() => {
    if (settled) draft.discard();
  });
  const [error, setError] = useState<string>();
  const input = useRef<HTMLTextAreaElement>(null);
  const editing = comment !== undefined;
  useLayoutEffect(() => {
    if (editing && !restored) input.current?.focus();
  }, [editing, restored]);
  // Leaving the page loses nothing that is kept; what is not (a secret, too long) is asked about as before.
  useUnsavedChanges(comment ? text !== comment.body && (draft.text === "" || draft.unsaved) : draft.unsaved);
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
    // Not the callbacks of mutate(): those are dropped when the form goes while the comment is on its way.
    change.mutateAsync({ id: comment?.id, body }).then(
      () => {
        notify(t(comment ? "issue.saved" : "issue.commentSent"));
        if (comment) {
          draft.discard();
          return onClose?.();
        }
        draft.delivered(body);
        input.current?.focus();
      },
      (err: unknown) => refuse(isApiError(err, "validation") && err.detail === "too_many_comments" ? t("issue.commentLimit") : errorMessage(t, err)),
    );
  };
  if (archived && !text) return null;
  return (
    <form className="issue-comment-form" onSubmit={submit} noValidate>
      {stale && (
        <div role="alert">
          <p>{t("issue.commentChanged")}</p>
          <p className="issue-theirs">{comment.body}</p>
        </div>
      )}
      <DraftNotice draft={{ restored: draft.restored, secret: draft.secret, tooLong: draft.tooLong, unsaved: draft.unsaved, discard: () => setText(comment?.body ?? "") }}
        onDiscard={() => input.current?.focus()} />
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
          <Button variant="ghost" onClick={() => {
            draft.discard();
            onClose?.();
          }}>
            {t("issue.cancel")}
          </Button>
        )}
      </div>
    </form>
  );
}
