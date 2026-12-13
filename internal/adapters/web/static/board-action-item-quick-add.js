(() => {
  let restoreQuickAddPopover = false;

  const setOpen = (toggle, open) => {
    const popover = document.getElementById(toggle?.getAttribute("aria-controls"));
    if (!toggle || !popover) return;
    toggle.setAttribute("aria-expanded", String(open));
    popover.hidden = !open;
  };

  document.body.addEventListener("click", event => {
    const toggle = event.target.closest("[data-action-item-quick-toggle]");
    if (toggle) {
      setOpen(toggle, toggle.getAttribute("aria-expanded") !== "true");
      return;
    }
    if (!event.target.closest("[data-action-item-quick-popover]")) {
      document.querySelectorAll('[data-action-item-quick-toggle][aria-expanded="true"]').forEach(openToggle => setOpen(openToggle, false));
    }
  });

  document.body.addEventListener("keydown", event => {
    if (event.key === "Escape") {
      const toggle = document.querySelector('[data-action-item-quick-toggle][aria-expanded="true"]');
      if (!toggle) return;
      setOpen(toggle, false);
      toggle.focus();
      return;
    }
    if (event.key !== "Enter" || (!event.ctrlKey && !event.metaKey)) return;
    if (!event.target.matches(".action-item-create-form textarea, .action-item-edit-form textarea, .action-item-quick-form textarea")) return;
    event.preventDefault();
    event.target.form.requestSubmit();
  });

  document.body.addEventListener("htmx:beforeSwap", event => {
    const { elt, target, xhr } = event.detail;
    if (!elt?.closest("#retro-live") && !target?.closest("#retro-live")) return;
    if (xhr?.status !== 400 && xhr?.status !== 409) return;
    event.detail.shouldSwap = true;
    event.detail.isError = false;
  });

  document.body.addEventListener("htmx:oobBeforeSwap", event => {
    if (event.detail.target?.id !== "retro-board-action") return;
    restoreQuickAddPopover = Boolean(document.querySelector('[data-action-item-quick-toggle][aria-expanded="true"]'));
  });

  document.body.addEventListener("htmx:oobAfterSwap", event => {
    if (event.detail.target?.id !== "retro-board-action") return;
    if (restoreQuickAddPopover) {
      const toggle = document.querySelector("[data-action-item-quick-toggle]");
      if (toggle) setOpen(toggle, true);
    }
    restoreQuickAddPopover = false;
  });

  document.body.addEventListener("htmx:afterRequest", event => {
    const form = event.detail.elt;
    if (form?.matches(".action-item-create-form") && event.detail.xhr.status === 204) {
      form.querySelector('textarea[name="body"]').value = "";
      form.querySelector('select[name="responsible_member_id"]').value = "";
    }
    if (!form?.matches(".action-item-quick-form") || event.detail.xhr.status !== 204) return;
    form.querySelector('textarea[name="body"]').value = "";
    form.querySelector('select[name="responsible_member_id"]').value = "";
    const toggle = document.querySelector("[data-action-item-quick-toggle]");
    if (toggle) setOpen(toggle, false);
  });
})();
