import { useEffect, useState } from "react";
import { HashRouter, useLocation, useNavigate } from "react-router";
import { Segmented } from "../ui/Segmented";
import { Button } from "../ui/Button";
import { REVIEW, STUCK, WORKING } from "./model";
import { ConceptWorld, useKept, type Density, type Variant } from "./state";
import { VariantA } from "./VariantA";
import { VariantB } from "./VariantB";
import "./concept.css";

const MOMENTS = [
  { to: "/", name: "1. Утро" },
  { to: "/tasks?new=1", name: "2. Новая задача" },
  { to: `/tasks/${WORKING.id}`, name: "3. Агент работает" },
  { to: `/tasks/${REVIEW.id}`, name: "4. Проверка" },
  { to: `/tasks/${STUCK.id}`, name: "5. Почему стоит" },
];
const asked = new URLSearchParams(location.search);

/** KIN-373: two skeletons to choose from. Addresses after the # are the app's own. `?v=a|b`, `?bar=0` hides the prototype's bar. */
export function Concept() {
  const [variant, setVariant] = useState<Variant>(asked.get("v") === "b" ? "b" : "a");
  const [keptDensity, setDensity] = useKept<Density>("density", "comfortable");
  const density = (asked.get("density") as Density | null) ?? keptDensity;
  const [theme, setTheme] = useState(asked.get("theme") ?? "system");
  useEffect(() => {
    if (theme === "system") document.documentElement.removeAttribute("data-theme");
    else document.documentElement.setAttribute("data-theme", theme);
  }, [theme]);
  return (
    <HashRouter>
      <ConceptWorld>
        <div className="ide-frame" data-density={density}>
          {asked.get("bar") !== "0" && (
            <section className="ide-proto" aria-label="Управление прототипом">
              <Segmented hideLegend dotless label="Вариант" value={variant} options={[{ value: "a", label: "А. Мастерская" }, { value: "b", label: "Б. Спокойный стол" }]} onChange={setVariant} />
              <Moments />
              <Segmented hideLegend dotless label="Плотность" value={density} options={[{ value: "comfortable", label: "Свободно" }, { value: "compact", label: "Плотно" }]} onChange={setDensity} />
              <Segmented hideLegend dotless label="Тема" value={theme} options={[{ value: "system", label: "Авто" }, { value: "light", label: "Светлая" }, { value: "dark", label: "Тёмная" }]} onChange={setTheme} />
            </section>
          )}
          {variant === "a" ? <VariantA /> : <VariantB />}
        </div>
      </ConceptWorld>
    </HashRouter>
  );
}

function Moments() {
  const navigate = useNavigate();
  const { pathname, search } = useLocation();
  return (
    <div className="actions">
      {MOMENTS.map((m) => <Button key={m.to} size="sm" variant="ghost" aria-pressed={pathname + search === m.to} onClick={() => void navigate(m.to)}>{m.name}</Button>)}
    </div>
  );
}
