(() => {
  const genericError = document.body.dataset.requestError || "The request failed. Refresh the page and try again.";
  const alert = document.getElementById("form-error-message");
  if (!alert) return;

  const clear = () => {
    alert.hidden = true;
    alert.textContent = "";
    document.querySelectorAll("[data-form-error]").forEach(message => {
      message.hidden = true;
      message.textContent = "";
      message.removeAttribute("role");
    });
  };

  document.body.addEventListener("htmx:beforeRequest", clear);
  document.body.addEventListener("htmx:beforeSwap", event => {
    const { xhr } = event.detail;
    if (!xhr || xhr.status < 400) return;
    if (event.detail.elt?.closest(".action-item-completion-form")) return;
    const contentType = xhr.getResponseHeader("Content-Type") || "";
    if (contentType.includes("text/html")) return;
    const response = xhr.responseText.trim();
    const message = contentType.includes("text/plain") && response
      ? response
      : genericError;
    const inline = event.detail.elt?.querySelector("[data-form-error]");
    if (inline) {
      inline.textContent = message;
      inline.setAttribute("role", "alert");
      inline.hidden = false;
    } else {
      alert.textContent = message;
      alert.hidden = false;
    }
    event.detail.shouldSwap = false;
    event.detail.isError = false;
  });

  document.body.addEventListener("htmx:sendError", () => {
    alert.textContent = genericError;
    alert.hidden = false;
  });
  document.body.addEventListener("htmx:timeout", () => {
    alert.textContent = genericError;
    alert.hidden = false;
  });
})();
