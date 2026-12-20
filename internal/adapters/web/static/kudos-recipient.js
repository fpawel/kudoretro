const uiText = document.body.dataset;
const normalizeRecipientName = (value) =>
  value.normalize("NFD").replace(/[\u0300-\u036f]/g, "").replace(/ё/gi, "е").toLocaleLowerCase(document.documentElement.lang || "en");

const renderRecipientAvatar = (option) => {
  const avatar = document.createElement(option.dataset.avatarUrl ? "img" : "span");
  avatar.className = "member-avatar member-avatar--sm";
  avatar.setAttribute("aria-hidden", "true");
  if (option.dataset.avatarUrl) {
    avatar.src = option.dataset.avatarUrl;
    avatar.alt = "";
    avatar.loading = "lazy";
  } else {
    avatar.textContent = option.dataset.avatarInitials || "";
    avatar.style.backgroundColor = option.dataset.avatarColor || "transparent";
  }
  return avatar;
};

const enhanceRecipientSelect = (select) => {
  const control = select.closest(".recipient-select-control");
  const combobox = control?.querySelector("[data-recipient-combobox]");
  const trigger = combobox?.querySelector("[data-recipient-trigger]");
  const popup = combobox?.querySelector("[data-recipient-popup]");
  const search = combobox?.querySelector("[data-recipient-search]");
  const listbox = combobox?.querySelector("[data-recipient-listbox]");
  const empty = combobox?.querySelector("[data-recipient-empty]");
  const selectedAvatar = combobox?.querySelector("[data-recipient-selected-avatar]");
  const selectedName = combobox?.querySelector("[data-recipient-selected-name]");
  const selectedJobTitle = combobox?.querySelector("[data-recipient-selected-job-title]");
  const error = control?.querySelector(".recipient-select-error");
  if (!control || !combobox || !trigger || !popup || !search || !listbox || !empty || !selectedAvatar || !selectedName || !selectedJobTitle || !error) return;

  const rows = new Map();
  let activeOption = null;
  const options = [...select.options].filter((option) => option.value);
  const showError = (message) => {
    error.textContent = message;
    error.hidden = false;
    select.setAttribute("aria-invalid", "true");
    trigger.setAttribute("aria-invalid", "true");
  };
  const clearError = () => {
    error.textContent = "";
    error.hidden = true;
    select.setAttribute("aria-invalid", "false");
    trigger.setAttribute("aria-invalid", "false");
  };
  const syncSelected = () => {
    const option = select.selectedOptions[0];
    selectedAvatar.replaceChildren();
    if (!option?.value) {
      selectedName.textContent = (uiText.recipientPlaceholder || "Choose someone to recognize");
      selectedName.classList.add("recipient-placeholder");
      selectedJobTitle.textContent = "";
      trigger.setAttribute("aria-valuetext", selectedName.textContent);
      trigger.removeAttribute("aria-activedescendant");
      return;
    }
    selectedName.textContent = option.dataset.name || option.textContent.trim();
    selectedJobTitle.textContent = option.dataset.jobTitle || "";
    selectedName.classList.remove("recipient-placeholder");
    trigger.setAttribute("aria-valuetext", selectedName.textContent);
    selectedAvatar.append(renderRecipientAvatar(option));
    for (const [candidate, row] of rows) {
      row.setAttribute("aria-selected", String(candidate === option));
    }
  };
  const setActive = (option) => {
    activeOption = option;
    for (const row of rows.values()) row.removeAttribute("aria-current");
    if (!option) {
      trigger.removeAttribute("aria-activedescendant");
      search.removeAttribute("aria-activedescendant");
      return;
    }
    const row = rows.get(option);
    row.setAttribute("aria-current", "true");
    trigger.setAttribute("aria-activedescendant", row.id);
    search.setAttribute("aria-activedescendant", row.id);
    row.scrollIntoView({ block: "nearest" });
  };
  const filterOptions = () => {
    const query = normalizeRecipientName(search.value.trim());
    let visibleCount = 0;
    const visibleEnabled = [];
    for (const [option, row] of rows) {
      const visible = normalizeRecipientName(option.dataset.name || option.textContent).includes(query);
      row.hidden = !visible;
      if (!visible) row.removeAttribute("aria-current");
      if (visible) {
        visibleCount++;
        if (!option.disabled) visibleEnabled.push(option);
      }
    }
    empty.hidden = visibleCount > 0;
    if (!activeOption || activeOption.disabled || !visibleEnabled.includes(activeOption)) {
      setActive(visibleEnabled[0] || null);
    }
  };
  const close = (restoreFocus) => {
    popup.hidden = true;
    trigger.setAttribute("aria-expanded", "false");
    trigger.removeAttribute("aria-activedescendant");
    search.removeAttribute("aria-activedescendant");
    if (restoreFocus) trigger.focus({ preventScroll: true });
  };
  const open = () => {
    popup.hidden = false;
    trigger.setAttribute("aria-expanded", "true");
    search.value = "";
    filterOptions();
    search.focus({ preventScroll: true });
  };
  const choose = (option) => {
    if (!option || option.disabled) return;
    select.value = option.value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
    clearError();
    syncSelected();
    close(true);
  };

  for (const [index, option] of options.entries()) {
    const row = document.createElement("div");
    row.id = `${listbox.id}-option-${index}`;
    row.className = "recipient-listbox-option";
    row.setAttribute("role", "option");
    row.setAttribute("aria-selected", String(option.selected));
    row.setAttribute("aria-disabled", String(option.disabled));
    row.dataset.value = option.value;
    row.append(renderRecipientAvatar(option));

    const name = document.createElement("span");
    name.className = "recipient-listbox-option-name";
    name.textContent = option.dataset.name || option.textContent.trim();
    row.append(name);
    if (option.dataset.jobTitle) {
      const title = document.createElement("small");
      title.className = "recipient-listbox-option-job-title";
      title.textContent = option.dataset.jobTitle;
      row.append(title);
    }
    if (option.disabled) {
      const note = document.createElement("small");
      note.textContent = (uiText.recipientNoted || "already recognized");
      row.append(note);
    }
    listbox.append(row);
    rows.set(option, row);
  }

  trigger.addEventListener("click", () => {
    if (popup.hidden) open();
    else close(false);
  });
  control.querySelector(`label[for="${select.id}"]`)?.addEventListener("click", (event) => {
    event.preventDefault();
    open();
  });
  trigger.addEventListener("keydown", (event) => {
    if (["ArrowDown", "Enter", " "].includes(event.key)) {
      event.preventDefault();
      if (popup.hidden) open();
      else search.focus({ preventScroll: true });
    }
  });
  search.addEventListener("input", filterOptions);
  search.addEventListener("keydown", (event) => {
    const visibleEnabled = [...rows].filter(([option, row]) => !option.disabled && !row.hidden).map(([option]) => option);
    if (event.key === "Escape") {
      event.preventDefault();
      close(true);
      return;
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      if (!visibleEnabled.length) return;
      const currentIndex = visibleEnabled.indexOf(activeOption);
      const delta = event.key === "ArrowDown" ? 1 : -1;
      const nextIndex = currentIndex < 0
        ? (delta > 0 ? 0 : visibleEnabled.length - 1)
        : (currentIndex + delta + visibleEnabled.length) % visibleEnabled.length;
      setActive(visibleEnabled[nextIndex]);
      return;
    }
    if (event.key === "Enter" && activeOption) {
      event.preventDefault();
      choose(activeOption);
    }
  });
  listbox.addEventListener("click", (event) => {
    const row = event.target.closest("[role='option']");
    if (!row) return;
    choose(options.find((option) => option.value === row.dataset.value));
  });
  document.addEventListener("click", (event) => {
    if (!popup.hidden && !combobox.contains(event.target)) close(false);
  });
  select.addEventListener("invalid", (event) => {
    event.preventDefault();
    showError(uiText.recipientRequired || "Choose someone to recognize.");
    trigger.focus({ preventScroll: true });
  });
  select.addEventListener("change", () => {
    clearError();
    syncSelected();
  });

  select.classList.add("recipient-select-enhanced");
  select.tabIndex = -1;
  combobox.hidden = false;
  syncSelected();
  if (select.getAttribute("aria-invalid") === "true") {
    trigger.setAttribute("aria-invalid", "true");
  }
};

document.querySelectorAll("[data-recipient-select]").forEach(enhanceRecipientSelect);
