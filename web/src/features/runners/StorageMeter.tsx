import { useTranslation } from "react-i18next";
import type { Level } from "../../ui/Badge";
import { Meter, type MeterTone } from "../../ui/Meter";

const TONE: Record<Level, MeterTone> = { info: "ok", ok: "ok", warning: "warning", high: "warning", critical: "danger" };

/**
 * KIN-268: how full a volume or a quota is, as the shared Meter. Its tone is the level the server decided, the same one
 * the badge beside it shows; an old report is muted, so it does not read as current. The figure is in the text beside it.
 */
export function StorageMeter({ label, percent, level, stale }: { label: string; percent: number; level: Level; stale?: boolean }) {
  const { t } = useTranslation();
  return <Meter size="mini" className="storage-meter" label={label} value={percent} valueText={t("storage.used", { percent })} tone={stale ? "muted" : TONE[level]} />;
}
