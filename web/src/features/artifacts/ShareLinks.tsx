import { useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { Artifact } from "../../api/types";
import { Button } from "../../ui/Button";
import { Checkbox } from "../../ui/Choice";
import { CopyButton } from "../../ui/CopyButton";
import { SelectField } from "../../ui/Field";
import { Input } from "../../ui/Input";
import { errorMessage } from "../../ui/errors";
import { FormAlert, Loading } from "../../ui/feedback";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { SHARE_TTLS, useCreateShare, useRevokeShare, useShares } from "./api";
import "./artifacts.css";

/**
 * External links of one artifact (KIN-133 API): create a link with a lifetime and one-time use (the URL is shown once,
 * with copy), then the live links with their state and Revoke where the caller may.
 */
export function ShareLinks({ taskId, a }: { taskId: string; a: Artifact }) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const notify = useNotify();
  const section = useRef<HTMLElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const q = useShares(taskId, a.id);
  const create = useCreateShare(taskId, a.id);
  const revoke = useRevokeShare(taskId, a.id);
  const [ttl, setTtl] = useState<number>(86_400);
  const [oneTime, setOneTime] = useState(true);
  const [made, setMade] = useState<{ id: string; url: string }>(); // the link just created: its URL is shown once
  const [error, setError] = useState<string>();

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setError(undefined);
    create.mutate({ ttl, oneTime }, { onSuccess: (r) => setMade({ id: r.share.id, url: r.url }), onError: (err) => setError(errorMessage(t, err)) });
  };
  // KIN-635: the row goes with its button, so the revocation is said and the focus stays in the section.
  const remove = (shareId: string) =>
    revoke.mutate(shareId, {
      onSuccess: () => {
        setMade((m) => (m?.id === shareId ? undefined : m));
        notify(t("artifacts.shares.revoked"));
        const at = document.activeElement;
        if (!at || at === document.body || section.current?.contains(at)) heading.current?.focus();
      },
      onError: (err) => setError(errorMessage(t, err)),
    });
  const live = q.data?.shares ?? [];
  return (
    <section ref={section} className="share-links" aria-labelledby={`${id}-title`}>
      <h3 ref={heading} id={`${id}-title`} tabIndex={-1} className="heading-text share-links-title">
        {t("artifacts.shares.title")}
      </h3>
      <p className="muted small">{t("artifacts.shares.intro")}</p>
      <FormAlert message={error} />
      <form className="share-form" onSubmit={submit}>
        <SelectField label={t("artifacts.shares.ttl")} measure="full" value={ttl} onChange={(e) => setTtl(Number(e.target.value))}>
          {SHARE_TTLS.map((s) => (
            <option key={s} value={s}>
              {t(`artifacts.shares.ttl_${s}`)}
            </option>
          ))}
        </SelectField>
        <Checkbox checked={oneTime} onCheckedChange={(on) => setOneTime(on)}>
          {t("artifacts.shares.oneTime")}
        </Checkbox>
        <Button type="submit" variant="primary" loading={create.isPending} loadingText={t("artifacts.shares.creating")}>
          {t("artifacts.shares.create")}
        </Button>
      </form>
      {made && (
        <div className="share-created" aria-live="polite">
          <label htmlFor={`${id}-url`}>{t("artifacts.shares.created")}</label>
          <div className="actions share-url">
            <Input id={`${id}-url`} className="share-url-input" readOnly value={made.url} onFocus={(e) => e.currentTarget.select()} />
            <CopyButton text={made.url} failedHint={t("artifacts.shares.copyFailed")} />
          </div>
        </div>
      )}
      {q.isPending ? (
        <Loading />
      ) : live.length > 0 ? (
        <ul className="plain-list share-list" aria-label={t("artifacts.shares.live")}>
          {live.map((s) => (
            <li key={s.id}>
              <span>
                {t(s.oneTime ? "artifacts.shares.kindOnce" : "artifacts.shares.kindMany")} ·{" "}
                {t("artifacts.shares.expires", { at: formatDateTime(s.expiresAt, i18n.language) })} ·{" "}
                {t("artifacts.shares.by", { login: s.createdBy })}
                {s.uses > 0 && <> · {t("artifacts.shares.uses", { count: s.uses })}</>}
              </span>
              {s.canRevoke && (
                <Button variant="danger" size="sm" disabled={revoke.isPending}
                  aria-label={t("artifacts.shares.revokeOne", { at: formatDateTime(s.createdAt, i18n.language) })}
                  onClick={() => remove(s.id)}>
                  {t("artifacts.shares.revoke")}
                </Button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted small">{t("artifacts.shares.none")}</p>
      )}
    </section>
  );
}
