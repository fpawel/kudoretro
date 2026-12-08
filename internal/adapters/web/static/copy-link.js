document.addEventListener("DOMContentLoaded", () => {
  const button = document.querySelector("[data-copy-link]");
  const container = button?.closest(".issued-link");
  const field = container?.querySelector("[data-copy-link-field]");
  const status = container?.querySelector("[data-copy-link-status]");
  if (!button || !field || !status) return;

  const originalText = button.textContent;
  let resetTimer;
  button.addEventListener("click", async () => {
  let copied = false;
  if (window.isSecureContext && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(field.value);
      copied = true;
    } catch (_) {}
  }

  if (!copied) {
    field.focus();
    field.select();
    field.setSelectionRange(0, field.value.length);
    try {
      copied = document.execCommand("copy");
    } catch (_) {}
  }

  window.clearTimeout(resetTimer);
  if (copied) {
    button.textContent = "Скопировано";
    status.textContent = "Скопировано";
    resetTimer = window.setTimeout(() => {
      button.textContent = originalText;
      status.textContent = "";
    }, 2000);
    return;
  }

  status.textContent = "Нажмите Ctrl+C или ⌘C";
  });
});
