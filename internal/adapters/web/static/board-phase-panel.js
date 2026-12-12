(() => {
  let restoreNotDonePopover = false;
  let restoreOpenActionItemsPopover = false;

  const setPopoverOpen = (toggle, open) => {
    const popupID = toggle?.getAttribute("aria-controls");
    const popup = popupID ? document.getElementById(popupID) : null;
    if (!toggle || !popup) return;
    toggle.setAttribute("aria-expanded", String(open));
    popup.hidden = !open;
  };

  const setOpenActionItems = (toggle, open) => {
    const popup = document.getElementById(toggle?.getAttribute("aria-controls"));
    if (!toggle || !popup) return;
    toggle.setAttribute("aria-expanded", String(open));
    popup.hidden = !open;
  };

  document.body.addEventListener("click", event => {
    const actionItemsToggle = event.target.closest("[data-open-action-items-toggle]");
    if (actionItemsToggle) {
      setOpenActionItems(actionItemsToggle, actionItemsToggle.getAttribute("aria-expanded") !== "true");
      return;
    }
    const toggle = event.target.closest("[data-voting-not-done-toggle]");
    if (toggle) {
      setPopoverOpen(toggle, toggle.getAttribute("aria-expanded") !== "true");
      return;
    }
    if (!event.target.closest(".voting-not-done-popup, .phase-open-action-items-popup")) {
      document.querySelectorAll('[data-voting-not-done-toggle][aria-expanded="true"]').forEach(openToggle => setPopoverOpen(openToggle, false));
      document.querySelectorAll('[data-open-action-items-toggle][aria-expanded="true"]').forEach(openToggle => setOpenActionItems(openToggle, false));
    }
  });

  document.body.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    const openToggle = document.querySelector('[data-voting-not-done-toggle][aria-expanded="true"]');
    if (openToggle) {
      setPopoverOpen(openToggle, false);
      openToggle.focus();
    }
    const actionItemsToggle = document.querySelector('[data-open-action-items-toggle][aria-expanded="true"]');
    if (actionItemsToggle) {
      setOpenActionItems(actionItemsToggle, false);
      actionItemsToggle.focus();
    }
  });

  document.body.addEventListener("htmx:oobBeforeSwap", event => {
    if (event.detail.target?.id !== "retro-board-action") return;
    restoreNotDonePopover = Boolean(document.querySelector('[data-voting-not-done-toggle][aria-expanded="true"]'));
    restoreOpenActionItemsPopover = Boolean(document.querySelector('[data-open-action-items-toggle][aria-expanded="true"]'));
  });

  document.body.addEventListener("htmx:oobAfterSwap", event => {
    if (event.detail.target?.id !== "retro-board-action") return;
    if (restoreNotDonePopover) {
      const toggle = document.querySelector("[data-voting-not-done-toggle]");
      setPopoverOpen(toggle, true);
    }
    if (restoreOpenActionItemsPopover) {
      const toggle = document.querySelector("[data-open-action-items-toggle]");
      setOpenActionItems(toggle, true);
    }
    restoreNotDonePopover = false;
    restoreOpenActionItemsPopover = false;
  });
})();
