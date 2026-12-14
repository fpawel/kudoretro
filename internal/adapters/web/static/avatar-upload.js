document.addEventListener("DOMContentLoaded", () => {
  const input = document.getElementById("profile-avatar-file"), stage = document.getElementById("avatar-crop-stage"), panel = document.getElementById("avatar-crop-panel"), image = document.getElementById("avatar-crop-image");
  const scaleInput = document.getElementById("avatar-crop-scale"), save = document.getElementById("profile-avatar-save"), reset = document.getElementById("profile-avatar-reset");
  const picker = document.querySelector(".profile-avatar-picker"), actions = document.querySelector(".avatar-upload-actions");
  if (!input || !stage || !panel || !image || !scaleInput || !save || !reset || !picker || !actions) return;

  const form = input.form, maxFileSize = 25 * 1024 * 1024;
  input.classList.add("avatar-file-input-enhanced");
  input.tabIndex = -1;
  actions.hidden = true;
  picker.addEventListener("keydown", (event) => {
    if (event.key !== "Enter" && event.key !== " ") return;
    event.preventDefault();
    input.click();
  });
  const cropFields = ["crop_x", "crop_y", "crop_size"].map((name) => {
    let field = form.querySelector(`input[name="${name}"]`);
    if (!field) {
      field = document.createElement("input");
      field.type = "hidden";
      field.name = name;
      form.append(field);
    }
    return field;
  });
  let objectURL = "";
  let naturalWidth = 0;
  let naturalHeight = 0;
  let zoom = 1;
  let offsetX = 0;
  let offsetY = 0;
  let drag = null;
  let error = document.getElementById("profile-avatar-error");

  const clearError = () => {
    input.setCustomValidity("");
    input.removeAttribute("aria-invalid");
    input.removeAttribute("aria-describedby");
    error?.remove();
    error = null;
  };
  const showError = (message) => {
    if (!error) {
      error = document.createElement("small");
      error.id = "profile-avatar-error";
      error.className = "field-error";
      error.setAttribute("role", "alert");
      picker.insertAdjacentElement("afterend", error);
    }
    error.textContent = message;
    input.setAttribute("aria-invalid", "true");
    input.setAttribute("aria-describedby", error.id);
  };
  const releaseURL = () => {
    image.onload = null;
    image.onerror = null;
    if (objectURL) URL.revokeObjectURL(objectURL);
    objectURL = "";
    image.removeAttribute("src");
  };
  const updateCrop = () => {
    const viewport = stage.clientWidth;
    const baseScale = viewport / Math.min(naturalWidth, naturalHeight);
    const width = naturalWidth * baseScale * zoom;
    const height = naturalHeight * baseScale * zoom;
    offsetX = Math.max(-(width - viewport) / 2, Math.min((width - viewport) / 2, offsetX));
    offsetY = Math.max(-(height - viewport) / 2, Math.min((height - viewport) / 2, offsetY));
    image.style.width = `${width}px`;
    image.style.height = `${height}px`;
    image.style.transform = `translate(-50%, -50%) translate(${offsetX}px, ${offsetY}px)`;
    const left = (viewport - width) / 2 + offsetX;
    const top = (viewport - height) / 2 + offsetY;
    cropFields[0].value = Math.max(0, -left / width).toFixed(6);
    cropFields[1].value = Math.max(0, -top / height).toFixed(6);
    cropFields[2].value = (1 / zoom).toFixed(6);
  };
  const resetCrop = () => {
    releaseURL();
    input.value = "";
    input.setCustomValidity("");
    clearError();
    panel.hidden = true;
    actions.hidden = true;
    reset.hidden = true;
    cropFields.forEach((field) => { field.value = ""; });
    picker.focus();
  };

  input.addEventListener("change", () => {
    const file = input.files && input.files[0];
    releaseURL();
    clearError();
    cropFields.forEach((field) => { field.value = ""; });
    if (!file) {
      panel.hidden = true;
      actions.hidden = true;
      return;
    }
    if (file.size > maxFileSize) {
      panel.hidden = true;
      actions.hidden = true;
      const message = document.body.dataset.photoTooLarge || "The file is too large";
      showError(message);
      input.setCustomValidity(message);
      return;
    }
    objectURL = URL.createObjectURL(file);
    scaleInput.value = "1";
    image.onload = () => {
      naturalWidth = image.naturalWidth;
      naturalHeight = image.naturalHeight;
      if (!naturalWidth || !naturalHeight) {
        actions.hidden = true;
        showError(document.body.dataset.imageReadError || "Could not read the image");
        return;
      }
      zoom = 1;
      offsetX = 0;
      offsetY = 0;
      panel.hidden = false;
      actions.hidden = false;
      reset.hidden = false;
      save.textContent = document.body.dataset.saveLabel || "Save";
      updateCrop();
      stage.focus();
    };
    image.onerror = () => {
      actions.hidden = true;
      showError(document.body.dataset.imageReadError || "Could not read the image");
    };
    image.src = objectURL;
  });
  reset.addEventListener("click", resetCrop);
  scaleInput.addEventListener("input", () => {
    zoom = Number(scaleInput.value);
    updateCrop();
  });
  stage.addEventListener("pointerdown", (event) => {
    drag = { x: event.clientX, y: event.clientY, offsetX, offsetY };
    stage.setPointerCapture(event.pointerId);
  });
  stage.addEventListener("pointermove", (event) => {
    if (!drag) return;
    offsetX = drag.offsetX + event.clientX - drag.x;
    offsetY = drag.offsetY + event.clientY - drag.y;
    updateCrop();
  });
  stage.addEventListener("pointerup", () => { drag = null; });
  stage.addEventListener("pointercancel", () => { drag = null; });
  stage.addEventListener("keydown", (event) => {
    const step = event.shiftKey ? 20 : 5;
    if (event.key === "ArrowLeft") offsetX -= step;
    else if (event.key === "ArrowRight") offsetX += step;
    else if (event.key === "ArrowUp") offsetY -= step;
    else if (event.key === "ArrowDown") offsetY += step;
    else if (event.key === "+" || event.key === "=") scaleInput.value = String(Math.min(4, Number(scaleInput.value) + 0.1));
    else if (event.key === "-") scaleInput.value = String(Math.max(1, Number(scaleInput.value) - 0.1));
    else return;
    event.preventDefault();
    zoom = Number(scaleInput.value);
    updateCrop();
  });
});
