import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Segmented } from "../ui/Segmented";
import { Atoms } from "./Atoms";
import { Icons } from "./Icons";
import { Molecules } from "./Molecules";
import { Navigation } from "./Navigation";
import { Organisms } from "./Organisms";
import { strings } from "./strings";
import { DENSITIES, showDensity, showTheme, THEMES, type GalleryDensity, type GalleryTheme } from "./theme";
import "./gallery.css";

/** The map of the sections, the icons, then one page per layer of the interface (test/layers.ts); the address keeps it: gallery.html?layer=molecules. */
const PAGES = { navigation: Navigation, icons: Icons, atoms: Atoms, molecules: Molecules, organisms: Organisms } as const;
type Layer = keyof typeof PAGES;
const fromAddress = (): Layer => {
  const layer = new URLSearchParams(location.search).get("layer");
  return layer !== null && Object.hasOwn(PAGES, layer) ? (layer as Layer) : "atoms";
};

/** Every component of web/src/ui in every state (KIN-333, KIN-339): the owner's and the developer's view of the set. */
export function Gallery() {
  const { i18n } = useTranslation();
  const lang = i18n.resolvedLanguage === "ru" ? "ru" : "en";
  const s = strings[lang];
  const [theme, setTheme] = useState<GalleryTheme>("system");
  const [density, setDensity] = useState<GalleryDensity>("comfortable");
  const [layer, setLayer] = useState(fromAddress);
  const Page = PAGES[layer];
  return (
    <main className="gallery">
      <h1>{s.layers[layer]}</h1>
      <p className="gallery-intro">{s.intros[layer]}</p>
      <div className="gallery-bar">
        <Segmented label={s.layer} value={layer} options={(Object.keys(PAGES) as Layer[]).map((x) => ({ value: x, label: s.layers[x] }))}
          onChange={(x) => {
            history.replaceState(null, "", `?layer=${x}`);
            setLayer(x);
          }} />
        <Segmented label={s.theme} value={theme} options={THEMES.map((x) => ({ value: x, label: s.themes[x] }))}
          onChange={(x) => {
            showTheme(x);
            setTheme(x);
          }} />
        <Segmented label={s.density} value={density} options={DENSITIES.map((x) => ({ value: x, label: s.densities[x] }))}
          onChange={(x) => {
            showDensity(x);
            setDensity(x);
          }} />
        <Segmented label={s.language} value={lang} options={[{ value: "en", label: "English" }, { value: "ru", label: "Русский" }]} onChange={(x) => void i18n.changeLanguage(x)} />
      </div>
      <div className="gallery-groups">
        <Page s={s} />
      </div>
    </main>
  );
}
