import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { CliText } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { ErrorState, FormAlert } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { useSdkInstall, useSetSdkInstall } from "./sdkInstall";

/**
 * The project's switch "machines install a missing SDK by themselves" (Go, Node.js): on until the Owner turns it off.
 * Only the Owner sees it: a machine then downloads and runs programs on the Owner's hardware. What is installed and
 * from where is never chosen here: the machine's closed list decides. Either change is confirmed, with what it means.
 */
export function SdkInstallCard({ projectId }: { projectId: string }) {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const q = useSdkInstall(projectId);
  const set = useSetSdkInstall(projectId);
  const [asking, setAsking] = useState(false);
  const [error, setError] = useState<string>();
  const s = q.data;
  if (!s) {
    return q.isError ? <ErrorState title={t("sdkInstall.unknown")} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} /> : null;
  }
  const to = s.enabled ? "off" : "on";
  async function put() {
    setError(undefined);
    try {
      await set.mutateAsync(!s!.enabled);
      notify(t(`sdkInstall.saved_${to}`));
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setAsking(false);
    }
  }
  return (
    <Card title={t("sdkInstall.title")} headingLevel={3} flat>
      <div className="autonomy-members">
        <p>{t(s.enabled ? "sdkInstall.on" : "sdkInstall.off")}</p>
        <p className="muted small">
          {s.decided && s.setAt ? t("autonomy.setBy", { by: s.setBy, at: formatDateTime(s.setAt, i18n.language) }) : t("sdkInstall.byDefault")}
        </p>
        {s.enabled && (
          <p className="muted small">
            <CliText>{t("sdkInstall.machineSwitch")}</CliText>
          </p>
        )}
        <FormAlert message={error} />
        <Button onClick={() => setAsking(true)} loading={set.isPending}>{t(`sdkInstall.turn_${to}`)}</Button>
        {asking && (
          <ConfirmDialog
            title={t(`sdkInstall.title_${to}`)}
            text={t(`sdkInstall.text_${to}`)}
            confirmLabel={t(`sdkInstall.turn_${to}`)}
            cancelLabel={t("autonomy.cancel")}
            tone="primary"
            busy={set.isPending}
            onConfirm={() => void put()}
            onCancel={() => setAsking(false)}
          />
        )}
      </div>
    </Card>
  );
}
