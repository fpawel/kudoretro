document.addEventListener("DOMContentLoaded", () => {
  const input = document.getElementById("profile-avatar-file");
  const preview = document.getElementById("profile-avatar-preview");
  if (!input || !preview) return;

  const maxFileSize = 25 * 1024 * 1024;
  const originalPreview = Array.from(preview.childNodes, (node) => node.cloneNode(true));
  let previewURL = "";
  let error = document.getElementById("profile-avatar-error");

  const releasePreview = () => {
    if (!previewURL) return;
    URL.revokeObjectURL(previewURL);
    previewURL = "";
  };

  const restorePreview = () => {
    releasePreview();
    preview.replaceChildren(...originalPreview.map((node) => node.cloneNode(true)));
  };

  const showError = (message) => {
    if (!error) {
      error = document.createElement("small");
      error.id = "profile-avatar-error";
      error.className = "field-error";
      error.setAttribute("role", "alert");
      input.insertAdjacentElement("afterend", error);
    }
    error.textContent = message;
    input.setAttribute("aria-invalid", "true");
    input.setAttribute("aria-describedby", error.id);
  };

  const clearError = () => {
    input.setCustomValidity("");
    input.removeAttribute("aria-invalid");
    input.removeAttribute("aria-describedby");
    error?.remove();
    error = null;
  };

  input.addEventListener("change", () => {
    const file = input.files && input.files[0];
    clearError();
    if (!file) {
      restorePreview();
      return;
    }
    if (file.size > maxFileSize) {
      restorePreview();
      const message = "Файл слишком большой";
      showError(message);
      input.setCustomValidity(message);
      input.reportValidity();
      return;
    }

    releasePreview();
    previewURL = URL.createObjectURL(file);
    const image = document.createElement("img");
    image.className = "member-avatar member-avatar--md";
    image.alt = "Предпросмотр фото профиля";
    image.src = previewURL;
    preview.replaceChildren(image);
  });

  input.form?.addEventListener("submit", (event) => {
    const file = input.files && input.files[0];
    if (!file || file.size <= maxFileSize) return;
    event.preventDefault();
    const message = "Файл слишком большой";
    showError(message);
    input.setCustomValidity(message);
    input.reportValidity();
  });
});
