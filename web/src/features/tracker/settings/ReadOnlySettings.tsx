import { useTranslation } from "react-i18next";
import type { BoardColumn, TrackerSettings } from "../../../api/types";
import { Card } from "../../../ui/Card";
import { DataTable, type Column } from "../../../ui/DataTable";
import { DescriptionList } from "../../../ui/DescriptionList";
import { storedName, TASK_STATES, toDraft } from "./model";
import { StateTarget } from "./StateTarget";
import { useCategoryName } from "./useCategoryName";

/** The board settings as text: for members (note: who may change them), and for everyone while YouTrack is in use. */
export function ReadOnlySettings({ settings: s, note }: { settings: TrackerSettings; note: boolean }) {
  const { t } = useTranslation();
  const categoryName = useCategoryName();
  const name = (c: BoardColumn) => storedName(c, categoryName);
  const auto = s.columns.find((c) => c.id === s.autoRunColumnId);
  const states = toDraft(s).states;
  const columns: Column<BoardColumn>[] = [
    { key: "name", header: t("trackerSettings.name"), render: name, className: "cell-main" },
    { key: "category", inList: "facts", header: t("trackerSettings.category"), render: (c) => categoryName(c.category) },
    { key: "wip", header: t("trackerSettings.wip"), render: (c) => c.wipLimit ?? t("trackerSettings.wipNone") },
    { key: "cards", header: t("trackerSettings.cardsHeader"), render: (c) => c.count },
  ];
  return (
    <>
      {note && <p className="muted">{t("trackerSettings.readOnly")}</p>}
      <Card title={t("trackerSettings.boardTitle")} headingLevel={3} flat>
        <DescriptionList
          items={[
            { key: "key", label: t("trackerSettings.key"), value: s.key },
            { key: "auto", label: t("trackerSettings.autoRun"), value: auto ? name(auto) : t("trackerSettings.autoRunOff") },
          ]}
        />
      </Card>
      <DataTable caption={t("trackerSettings.columnsTable")} showCaption columns={columns} rows={s.columns} rowKey={(c) => c.id} listBelow={480} />
      <Card title={t("trackerSettings.statesTitle")} headingLevel={3} flat>
        <DescriptionList
          items={TASK_STATES.map((st) => ({
            key: st,
            label: t(`tasks.state_${st}`),
            value: <StateTarget category={states[st] ?? ""} columns={s.columns.map((c) => ({ category: c.category, name: name(c) }))} />,
          }))}
        />
      </Card>
    </>
  );
}
