document.addEventListener("htmx:sseMessage", event => {
  if (event.detail?.type === "retro-deleted") {
    window.location.assign("/retrospectives?notice=retro-deleted");
  }
});
