(() => {
  const previousStates = new WeakMap();
  const errorMessages = new Map([
    [400, "Не удалось изменить состояние договорённости. Обновите страницу и попробуйте ещё раз."],
    [403, "У вас нет прав менять эту договорённость."],
    [409, "Договорённость больше недоступна для изменения."],
  ]);

  const completionForm = element => element?.closest?.(".action-item-completion-form");

  document.body.addEventListener("htmx:beforeRequest", event => {
    const form = completionForm(event.detail.elt);
    if (!form) return;
    const checkbox = form.querySelector('input[type="checkbox"][name="completed"]');
    if (!checkbox) return;
    previousStates.set(form, !checkbox.checked);
    const error = form.querySelector(".action-item-completion-error");
    if (error) {
      error.textContent = "";
      error.hidden = true;
    }
  });

  document.body.addEventListener("htmx:beforeSwap", event => {
    const form = completionForm(event.detail.elt);
    if (!form || !errorMessages.has(event.detail.xhr?.status)) return;
    event.detail.shouldSwap = false;
    event.detail.isError = false;
  });

  document.body.addEventListener("htmx:afterRequest", event => {
    const form = completionForm(event.detail.elt);
    if (!form) return;
    const status = event.detail.xhr?.status;
    const error = form.querySelector(".action-item-completion-error");
    if (errorMessages.has(status)) {
      const checkbox = form.querySelector('input[type="checkbox"][name="completed"]');
      if (checkbox && previousStates.has(form)) checkbox.checked = previousStates.get(form);
      if (error) {
        error.textContent = errorMessages.get(status);
        error.hidden = false;
      }
    }
    previousStates.delete(form);
  });
})();
