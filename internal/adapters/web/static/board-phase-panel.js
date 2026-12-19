(() => {
  let restoreNotDonePopover = false;

  const setPopoverOpen = (toggle, open) => {
    const popupID = toggle?.getAttribute("aria-controls");
    const popup = popupID ? document.getElementById(popupID) : null;
    if (!toggle || !popup) return;
    toggle.setAttribute("aria-expanded", String(open));
    popup.hidden = !open;
  };



  document.body.addEventListener("click", event => {
    const toggle = event.target.closest("[data-voting-not-done-toggle]");
    if (toggle) {
      setPopoverOpen(toggle, toggle.getAttribute("aria-expanded") !== "true");
      return;
    }
    if (!event.target.closest(".voting-not-done-popup")) {
      document.querySelectorAll('[data-voting-not-done-toggle][aria-expanded="true"]').forEach(openToggle => setPopoverOpen(openToggle, false));
    }
  });

  document.body.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    const openToggle = document.querySelector('[data-voting-not-done-toggle][aria-expanded="true"]');
    if (openToggle) {
      setPopoverOpen(openToggle, false);
      openToggle.focus();
    }
  });

  document.body.addEventListener("htmx:oobBeforeSwap", event => {
    if (event.detail.target?.id !== "retro-board-action") return;
    restoreNotDonePopover = Boolean(document.querySelector('[data-voting-not-done-toggle][aria-expanded="true"]'));
  });

  document.body.addEventListener("htmx:oobAfterSwap", event => {
    if (event.detail.target?.id !== "retro-board-action") return;
    if (restoreNotDonePopover) {
      const toggle = document.querySelector("[data-voting-not-done-toggle]");
      setPopoverOpen(toggle, true);
    }
    restoreNotDonePopover = false;
  });
})();
