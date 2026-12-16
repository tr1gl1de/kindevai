import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { loadFullCatalogue } from "../../i18n";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { FormAlert } from "../../ui/feedback";
import { coreErrorMessage } from "../../ui/coreErrors";
import { useNotify } from "../../ui/notify";
import { useAnswerMemberStartsNotice, useMemberStartsNotice } from "../autonomy/memberStarts";
import { useSettled } from "./api";

/**
 * Once, after an update (KIN-384): in these projects members can create tasks but not start agents. The Owner allows it
 * here, or closes the notice and nothing changes. Who cannot read it misses nothing: the setting is in the project.
 */
export function MemberStartsNotice({ onSettled }: { onSettled?: () => void }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const q = useMemberStartsNotice();
  const answer = useAnswerMemberStartsNotice();
  const projects = q.data?.projects ?? [];
  const some = projects.length > 0;
  const [words, setWords] = useState(false); // the notice's strings are not in the first load
  useEffect(() => {
    if (some) void loadFullCatalogue(i18n).then(() => setWords(true), () => undefined);
  }, [some, i18n]);
  useSettled(q.isPending || (some && !words), onSettled);
  const [error, setError] = useState<string>();
  async function send(allow: boolean) {
    setError(undefined);
    try {
      await answer.mutateAsync({ projects: projects.map((p) => p.id), allow });
      if (allow) notify(t("memberStarts.start_saved_on"));
    } catch (err) {
      setError(coreErrorMessage(t, err));
    }
  }
  if (!some || !words) return null;
  return (
    <Card title={t("memberStarts.noticeTitle")}>
      <p>{t("memberStarts.noticeText", { projects: projects.map((p) => p.name).join(", ") })}</p>
      <p className="muted">{t("memberStarts.noticeSafe")}</p>
      <FormAlert message={error} />
      <div className="actions">
        <Button loading={answer.isPending} onClick={() => void send(true)}>{t("memberStarts.start_on")}</Button>
        <Button variant="ghost" disabled={answer.isPending} onClick={() => void send(false)}>{t("memberStarts.noticeClose")}</Button>
      </div>
    </Card>
  );
}
