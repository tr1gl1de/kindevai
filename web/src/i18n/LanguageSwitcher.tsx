import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Select } from "../ui/Input";
import { LOCALES, type Locale } from ".";

const NAMES: Record<Locale, string> = { en: "English", ru: "Русский" };

export function LanguageSwitcher({ className }: { className?: string }) {
  const { t, i18n } = useTranslation();
  const id = useId();
  return (
    <span className={className ? `language-switcher ${className}` : "language-switcher"}>
      <label htmlFor={id}>{t("language.label")}</label>{" "}
      <Select id={id} value={i18n.resolvedLanguage} onChange={(e) => void i18n.changeLanguage(e.target.value)}>
        {LOCALES.map((l) => (
          <option key={l} value={l} lang={l}>
            {NAMES[l]}
          </option>
        ))}
      </Select>
    </span>
  );
}
