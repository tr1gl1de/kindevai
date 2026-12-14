import { useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { isApiError } from "../../../api/client";
import type { BoardColumn, IssueCard } from "../../../api/types";
import { Button } from "../../../ui/Button";
import { Input } from "../../../ui/Input";
import { errorMessage } from "../../../ui/errors";
import { useNotify } from "../../../ui/notify";
import { useCreateIssue } from "./api";
import { columnTitle } from "./BoardCard";

const MAX_TITLE = 200;

/**
 * Quick create at the foot of a column: "Add card" opens a one-field form; Enter creates the card in this column and
 * keeps the form open for the next one, Escape closes it. Errors stay next to the field with the text kept.
 */
export function QuickCreate({ projectId, column, onCreated }: {
  projectId: string;
  column: BoardColumn;
  /** Right before the board is read again with the new card. */
  onCreated: (card: IssueCard) => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const navigate = useNavigate();
  const create = useCreateIssue(projectId, onCreated);
  const [open, setOpen] = useState(false);
  const [title, setTitle] = useState("");
  const [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const id = useId();
  const name = columnTitle(t, column);

  const close = () => {
    setOpen(false);
    setError("");
    setTitle("");
    window.setTimeout(() => opener.current?.focus(), 0);
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const text = title.trim();
    if (!text) {
      setError(t("board.titleRequired"));
      input.current?.focus();
      return;
    }
    setError("");
    create.mutate(
      { title: text, columnId: column.id },
      {
        onSuccess: (card) => {
          setTitle("");
          notify(t("board.created", { key: card.key, column: name }), {
            action: { label: t("board.openCreated"), run: () => void navigate(`/issues/${encodeURIComponent(card.key)}`) },
          });
          input.current?.focus();
        },
        onError: (err) => {
          setError(isApiError(err, "rate_limited") ? t("board.rateLimited") : errorMessage(t, err));
          input.current?.focus();
        },
      },
    );
  };

  if (!open) {
    return (
      <Button
        ref={opener}
        variant="ghost"
        className="board-add"
        onClick={() => {
          setOpen(true);
          window.setTimeout(() => input.current?.focus(), 0);
        }}
      >
        <span aria-hidden="true">+</span> {t("board.addCard")}{" "}
        <span className="visually-hidden">{t("board.toColumn", { column: name })}</span>
      </Button>
    );
  }
  return (
    <form className="board-create" onSubmit={submit} aria-label={t("board.addCardTo", { column: name })} noValidate>
      <label htmlFor={id}>{t("board.cardTitle")}</label>
      <Input
        ref={input}
        id={id}
        value={title}
        maxLength={MAX_TITLE}
        autoComplete="off"
        invalid={!!error}
        aria-describedby={error ? `${id}-error` : undefined}
        onChange={(e) => setTitle(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.preventDefault();
            close();
          }
        }}
      />
      {error && (
        <p id={`${id}-error`} className="field-error" role="alert">
          {error}
        </p>
      )}
      <div className="board-create-actions">
        <Button type="submit" variant="primary" size="sm" loading={create.isPending} loadingText={t("board.creating")}>
          {t("board.create")}
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={close}>
          {t("board.cancel")}
        </Button>
      </div>
    </form>
  );
}
