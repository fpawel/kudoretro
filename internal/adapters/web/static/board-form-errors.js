document.body.addEventListener("htmx:beforeSwap", event => {
  const { elt, target, xhr } = event.detail;
  if (!elt?.closest("#retro-live") && !target?.closest("#retro-live")) return;
  if (xhr?.status !== 400 && xhr?.status !== 409) return;
  event.detail.shouldSwap = true;
  event.detail.isError = false;
});
