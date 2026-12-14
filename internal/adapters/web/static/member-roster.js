(() => {
  const genericSaveError = document.body.dataset.memberSaveError || "Could not save the name. Try again.";
  document.addEventListener("click", (event) => {
    const open = event.target.closest("[data-roster-name-open]");
    if (open) {
      const editor = open.closest("[data-roster-name-editor]");
      const popover = editor?.querySelector("[data-roster-name-popover]");
      if (!popover) return;
      document.querySelectorAll("[data-roster-name-popover]:not([hidden])").forEach((item) => {
        if (item !== popover) item.hidden = true;
      });
      popover.hidden = false;
      const input = popover.querySelector("[data-roster-name-input]");
      input?.focus();
      input?.select();
      return;
    }
    const cancel = event.target.closest("[data-roster-name-cancel]");
    if (cancel) {
      const popover = cancel.closest("[data-roster-name-popover]");
      if (popover) popover.hidden = true;
      return;
    }
    if (!event.target.closest("[data-roster-name-popover]")) {
      document.querySelectorAll("[data-roster-name-popover]:not([hidden])").forEach((item) => { item.hidden = true; });
    }
  });

  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    const popover = event.target.closest("[data-roster-name-popover]");
    if (!popover) return;
    popover.hidden = true;
    popover.closest("[data-roster-name-editor]")?.querySelector("[data-roster-name-open]")?.focus();
  });

  document.addEventListener("htmx:beforeSwap", (event) => {
    const detail = event.detail;
    if (!detail?.xhr || !detail.target?.matches("tr[id^='roster-member-']")) return;
    const row = detail.target;
    if (detail.xhr.status < 400) {
      const parsed = new DOMParser().parseFromString(detail.xhr.responseText, "text/html");
      const replacement = parsed.querySelector(`tr#${CSS.escape(row.id)}`);
      if (replacement) row.replaceWith(replacement);
      else {
        const error = row.querySelector("[data-roster-name-error]");
        const popover = row.querySelector("[data-roster-name-popover]");
        if (error) {
          error.textContent = genericSaveError;
          error.hidden = false;
          popover.hidden = false;
        }
      }
      detail.shouldSwap = false;
      event.stopPropagation();
      return;
    }
    const popover = row.querySelector("[data-roster-name-popover]");
    const error = popover?.querySelector("[data-roster-name-error]");
    if (error) {
      error.textContent = detail.xhr.responseText.trim() || genericSaveError;
      error.hidden = false;
      popover.hidden = false;
    }
    detail.shouldSwap = false;
    detail.isError = false;
    event.stopPropagation();
  });
})();
