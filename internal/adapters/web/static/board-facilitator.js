(() => {
  let restorePopover = false;

  const setOpen = (toggle, open) => {
    const popover = document.getElementById(toggle?.getAttribute("aria-controls"));
    if (!toggle || !popover) return;
    toggle.setAttribute("aria-expanded", String(open));
    popover.hidden = !open;
  };

  document.body.addEventListener("click", event => {
    const toggle = event.target.closest("[data-facilitator-reassignment-toggle]");
    if (toggle) {
      setOpen(toggle, toggle.getAttribute("aria-expanded") !== "true");
      return;
    }
    if (!event.target.closest("[data-facilitator-reassignment-popover]")) {
      document.querySelectorAll('[data-facilitator-reassignment-toggle][aria-expanded="true"]').forEach(openToggle => setOpen(openToggle, false));
    }
  });

  document.body.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    const toggle = document.querySelector('[data-facilitator-reassignment-toggle][aria-expanded="true"]');
    if (!toggle) return;
    setOpen(toggle, false);
    toggle.focus();
  });

  document.body.addEventListener("htmx:oobBeforeSwap", event => {
    if (event.detail.target?.id !== "retro-facilitator") return;
    restorePopover = Boolean(document.querySelector('[data-facilitator-reassignment-toggle][aria-expanded="true"]'));
  });

  document.body.addEventListener("htmx:oobAfterSwap", event => {
    if (event.detail.target?.id !== "retro-facilitator") return;
    if (restorePopover) {
      const toggle = document.querySelector("[data-facilitator-reassignment-toggle]");
      if (toggle) setOpen(toggle, true);
    }
    restorePopover = false;
  });

  document.body.addEventListener("htmx:afterRequest", event => {
    if (!event.detail.elt?.matches(".facilitator-reassignment form") || event.detail.xhr.status !== 204) return;
    const toggle = document.querySelector("[data-facilitator-reassignment-toggle]");
    if (toggle) setOpen(toggle, false);
  });
})();
