(() => {
  const form = document.querySelector("[data-member-profile-form]");
  if (!form) return;

  const saveButton = form.querySelector('button[type="submit"]');
  const fields = [...form.querySelectorAll("input:not([type=hidden])")];
  if (!saveButton || fields.length === 0) return;

  const updateSaveButton = () => {
    saveButton.disabled = fields.every(field => field.value === field.defaultValue);
  };

  form.addEventListener("input", updateSaveButton);
  form.addEventListener("change", updateSaveButton);
  form.addEventListener("reset", () => requestAnimationFrame(updateSaveButton));
  updateSaveButton();
})();
