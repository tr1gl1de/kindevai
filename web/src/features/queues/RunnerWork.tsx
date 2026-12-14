import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Button, buttonClass } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { errorMessage } from "../../ui/errors";
import { Loading } from "../../ui/feedback";
import { useProjects } from "../projects/api";
import { useAgentQueues } from "./api";
import { GroupWork, RunnerLoad } from "./QueueItems";
import { runnerName } from "./runnerName";
import { Icon } from "../../ui/Icon";
import { queuesIcon } from "../../ui/icons";

/** The runner page's Work section (KIN-247): what this machine does now and what waits for it. */
export function RunnerWork({ runnerId }: { runnerId: string }) {
  const { t } = useTranslation();
  const q = useAgentQueues();
  const projects = useProjects();
  const r = q.data?.runners.find((x) => x.id === runnerId);
  return (
    <Card
      title={t("queues.runnerWork")}
      className="page-section"
      actions={<Link className={buttonClass("ghost", "sm")} to="/queues?view=runners"><Icon of={queuesIcon} size={16} />{t("queues.openQueue")}</Link>}
    >
      {q.isPending ? (
        <Loading />
      ) : !q.data ? (
        <>
          <p role="alert">{errorMessage(t, q.error)}</p>
          <Button size="sm" onClick={() => void q.refetch()}>{t("app.retry")}</Button>
        </>
      ) : !r ? (
        <p className="muted">{t("queues.idle")}</p>
      ) : (
        <>
          <p className="muted small"><RunnerLoad r={r} /></p>
          <GroupWork
            running={r.running}
            queued={r.queued}
            showRunner={false}
            names={{
              project: (id) => projects.data?.find((p) => p.id === id)?.name,
              runner: (id) => runnerName(t, id, q.data.runners.find((x) => x.id === id)?.name),
            }}
          />
        </>
      )}
    </Card>
  );
}
