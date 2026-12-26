import { useQuery } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { IssueDetail, IssueLinkKind } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { errorMessage } from "../../../ui/errors";
import { SelectField, TextField } from "../../../ui/Field";
import { FormAlert } from "../../../ui/feedback";
import { useNotify } from "../../../ui/notify";
import { boardViewKey, fetchBoard } from "../board/api";
import { boardPath, NO_FILTERS } from "../board/model";
import { useChangeLink } from "./api";
import { cardKey, isArchived } from "./model";

const KINDS: readonly IssueLinkKind[] = ["blocked_by", "blocks", "subtask", "parent", "relates"];

function linkError(t: TFunction, e: unknown, key: string, other: string): string {
  if (isApiError(e, "link_exists")) return t("issue.linkExists");
  if (isApiError(e, "validation")) {
    if (e.detail === "link_cycle") return t("issue.linkCycle", { key, other });
    if (e.detail === "parent_cycle") return t("issue.linkParentCycle", { key, other });
    if (e.detail === "has_parent") return t("issue.linkHasParent");
    if (e.detail === "link_issue_unknown") return t("issue.linkUnknown", { key: other });
    if (e.detail === "self_link") return t("issue.linkSelf");
    if (e.detail === "too_many_links") return t("issue.linkLimit");
  }
  return errorMessage(t, e);
}

/** The card's links by kind, with add and remove. */
export function Links({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const change = useChangeLink(issue);
  const [error, setError] = useState<string>();
  const heading = useRef<HTMLDivElement>(null);
  const archived = isArchived(issue);
  return (
    <Card title={t("issue.links")} className="issue-links" flat>
      <div ref={heading} tabIndex={-1} className="issue-links-list">
        {issue.links.length === 0 && <p className="muted">{t("issue.noLinks")}</p>}
        {KINDS.map((kind) => {
          const links = issue.links.filter((l) => l.kind === kind);
          if (links.length === 0) return null;
          return (
            <section key={kind} aria-label={t(`issue.link_${kind}`)}>
              <h3>{t(`issue.link_${kind}`)}</h3>
              <ul className="plain-list touch-links">
                {links.map(({ issue: o }) => (
                  <li key={o.id}>
                    <Link to={`/issues/${encodeURIComponent(o.key)}`}>
                      {o.key} {o.title}
                    </Link>
                    <Badge tone={o.done ? "success" : "neutral"}>{t(o.done ? "issue.linkDone" : "issue.linkOpen")}</Badge>
                    {!archived && (
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={change.isPending}
                        aria-label={t("issue.removeLink", { key: o.key })}
                        onClick={() => {
                          setError(undefined);
                          change.mutate(
                            { add: false, link: { kind, issueKey: o.key } },
                            {
                              onSuccess: () => {
                                notify(t("issue.linkRemoved", { key: o.key }));
                                heading.current?.focus(); // the button goes away with its link
                              },
                              // Someone removed it first: that is what was asked for; the list reloads.
                              onError: (e) => !isApiError(e, "not_found") && setError(linkError(t, e, issue.key, o.key)),
                            },
                          );
                        }}
                      >
                        {t("issue.removeLinkShort")}
                      </Button>
                    )}
                  </li>
                ))}
              </ul>
            </section>
          );
        })}
      </div>
      <FormAlert message={error} />
      {!archived && <AddLink issue={issue} />}
    </Card>
  );
}

function AddLink({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const change = useChangeLink(issue);
  const [kind, setKind] = useState<IssueLinkKind>("blocked_by");
  const [text, setText] = useState("");
  const [error, setError] = useState<string>();
  const [wanted, setWanted] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const listId = useId();
  // Suggestions: the board's cards, loaded when the field is first used.
  const board = useQuery({
    queryKey: boardViewKey(issue.projectId, NO_FILTERS),
    queryFn: ({ signal }) => fetchBoard(boardPath(issue.projectId, NO_FILTERS), signal),
    enabled: wanted,
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const other = cardKey(text, issue.key);
    const refuse = (message: string) => {
      setError(message);
      input.current?.focus();
    };
    if (!other) return refuse(t("issue.linkRequired"));
    setError(undefined);
    change.mutate(
      { add: true, link: { kind, issueKey: other } },
      {
        onSuccess: () => {
          setText("");
          notify(t("issue.linkAdded", { key: other }));
          input.current?.focus();
        },
        onError: (err) => refuse(linkError(t, err, issue.key, other)),
      },
    );
  };

  return (
    <form className="issue-add-link" onSubmit={submit} noValidate aria-label={t("issue.addLink")}>
      <SelectField label={t("issue.linkKind")} measure="short" value={kind} onChange={(e) => setKind(e.target.value as IssueLinkKind)}>
        {KINDS.map((k) => (
          <option key={k} value={k}>
            {t(`issue.linkKind_${k}`)}
          </option>
        ))}
      </SelectField>
      <TextField
        ref={input}
        label={t("issue.linkCard")}
        measure="short"
        value={text}
        error={error}
        hint={t("issue.linkHint", { key: `${issue.key.slice(0, issue.key.lastIndexOf("-"))}-1` })}
        autoComplete="off"
        list={listId}
        onFocus={() => setWanted(true)}
        onChange={(e) => setText(e.target.value)}
      />
      <datalist id={listId}>
        {board.data?.issues.filter((c) => c.key !== issue.key).map((c) => <option key={c.id} value={c.key}>{c.title}</option>)}
      </datalist>
      <div className="actions issue-form-actions">
        <Button type="submit" loading={change.isPending} loadingText={t("issue.adding")}>
          {t("issue.addLink")}
        </Button>
      </div>
    </form>
  );
}
