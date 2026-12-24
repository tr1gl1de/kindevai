import { Component, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../ui/Button";

function Failed({ reload }: { reload: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="error-state">
      <p role="alert" className="error-state-title">
        {t("app.loadFailed")}
      </p>
      <Button onClick={reload}>
        {t("app.reload")}
      </Button>
    </div>
  );
}

/**
 * KIN-161: pages load lazily, so a tab or Telegram webview opened before a deploy can ask for a chunk that no longer
 * exists. Instead of a blank screen it says so and offers a reload (which fetches the new index.html); `quiet`: an
 * extra the page is whole without is left out; `onFail` hears of it.
 */
export class ChunkErrorBoundary extends Component<{ children: ReactNode; reload?: () => void; quiet?: boolean; onFail?: () => void }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch() {
    this.props.onFail?.();
  }

  render() {
    if (!this.state.failed) return this.props.children;
    if (this.props.quiet) return null;
    return <Failed reload={this.props.reload ?? (() => window.location.reload())} />;
  }
}
