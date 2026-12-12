// KIN-294: select a screenshot to enlarge it (the browser's own dialog, no library). Without JavaScript the link opens the file.
document.addEventListener("click", (e) => {
  const link = e.target instanceof Element ? e.target.closest("a.kv-shot") : null;
  if (!link || e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
  const shown = [...link.querySelectorAll("img")].find((i) => i.getClientRects().length > 0);
  if (!shown) return;
  e.preventDefault();
  const dialog = document.createElement("dialog");
  dialog.className = "kv-zoom";
  dialog.setAttribute("aria-label", shown.alt);
  const close = document.createElement("button");
  close.type = "button";
  close.textContent = document.documentElement.lang.startsWith("ru") ? "Закрыть" : "Close";
  const image = new Image(Number(shown.getAttribute("width")), Number(shown.getAttribute("height")));
  image.src = shown.src;
  image.alt = shown.alt;
  const scroll = document.createElement("div");
  scroll.append(image);
  dialog.append(close, scroll);
  dialog.addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => dialog.remove());
  document.body.append(dialog);
  dialog.showModal();
});
