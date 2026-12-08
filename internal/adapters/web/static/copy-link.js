let resetTimer;

const bindCopyButton = (button) => {
  if (button.dataset.copyBound) return;
  const container = button.closest(".issued-link");
  const field = container?.querySelector("[data-copy-link-field]");
  const status = container?.querySelector("[data-copy-link-status]");
  if (!field || !status) return;
  button.dataset.copyBound = "true";

  button.addEventListener("click", async () => {
  const originalText = button.dataset.originalText || button.textContent;
  button.dataset.originalText = originalText;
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
};

const bindCopyButtons = () => {
  document.querySelectorAll("[data-copy-link]").forEach(bindCopyButton);
};

bindCopyButtons();
new MutationObserver(bindCopyButtons).observe(document.documentElement, {
  childList: true,
  subtree: true,
});
