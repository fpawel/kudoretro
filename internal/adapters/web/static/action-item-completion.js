(() => {
  const previousStates = new WeakMap();
  const genericError = document.body.dataset.genericSaveError || "Could not save. Refresh the page and try again.";

  const completionForm = element => element?.closest?.(".action-item-completion-form");
  const failedResponse = xhr => !xhr || xhr.status < 200 || xhr.status >= 300;
  const responseError = xhr => {
    if (!xhr || xhr.status === 0 || xhr.status >= 500) return genericError;
    return xhr.responseText?.trim() || genericError;
  };

  const showFailure = (form, message) => {
    const checkbox = form.querySelector('input[type="checkbox"][name="completed"]');
    if (checkbox && previousStates.has(form)) checkbox.checked = previousStates.get(form);
    const error = form.querySelector(".action-item-completion-error");
    if (error) {
      error.textContent = message;
      error.hidden = false;
    }
    previousStates.delete(form);
  };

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
    if (!form || !failedResponse(event.detail.xhr)) return;
    event.detail.shouldSwap = false;
    event.detail.isError = false;
  });

  document.body.addEventListener("htmx:afterRequest", event => {
    const form = completionForm(event.detail.elt);
    if (!form) return;
    const xhr = event.detail.xhr;
    if (failedResponse(xhr)) showFailure(form, responseError(xhr));
    else previousStates.delete(form);
  });

  for (const eventName of ["htmx:sendError", "htmx:timeout"]) {
    document.body.addEventListener(eventName, event => {
      const form = completionForm(event.detail.elt);
      if (form) showFailure(form, genericError);
    });
  }
})();
