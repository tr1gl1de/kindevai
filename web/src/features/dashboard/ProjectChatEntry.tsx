import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router";
import { loadFullCatalogue } from "../../i18n";
import { buttonClass } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { chatIcon } from "../../ui/icons";
import type { Menu } from "../../ui/Menu";
import { canChat } from "../projectChat/panel";
import { useProjects } from "../projects/queries";

/**
 * KIN-575: the way into the project chat from the Overview, for who manages a project: one project is a link, several
 * are a menu of their names. Only navigation: the chat's page checks the access again.
 */
export function ProjectChatEntry() {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const managed = useProjects().data?.filter(canChat) ?? [];
  const some = managed.length > 0;
  const several = managed.length > 1;
  // The chat's strings are not in the first load, and only who has several projects downloads the menu.
  const [got, setGot] = useState<{ menu?: typeof Menu }>();
  useEffect(() => {
    if (!some) return;
    void Promise.all([several ? import("../../ui/Menu") : undefined, loadFullCatalogue(i18n)]).then(
      ([m]) => setGot({ menu: m?.Menu }),
      () => undefined, // did not arrive: the Overview goes on without the shortcut
    );
  }, [some, several, i18n]);
  if (!some || !got) return null;
  const chat = (id: string) => `/projects/${encodeURIComponent(id)}/chat`;
  const label = t("projectChat.title");
  if (!several) {
    return (
      <Link className={buttonClass()} to={chat(managed[0]!.id)}>
        <Icon of={chatIcon} />
        {label}
      </Link>
    );
  }
  return (
    got.menu && (
      <got.menu
        label={label}
        textIcon={<Icon of={chatIcon} />}
        items={managed.map((p) => ({ id: p.id, label: p.name, onSelect: () => void navigate(chat(p.id)) }))}
      />
    )
  );
}
