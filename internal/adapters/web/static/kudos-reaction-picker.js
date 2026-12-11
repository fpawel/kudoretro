document.addEventListener("pointerdown", event => {
  document.querySelectorAll(".kudos-reaction-picker[open]").forEach(picker => {
    if (!picker.contains(event.target)) picker.open = false;
  });
});

document.addEventListener("keydown", event => {
  if (event.key !== "Escape") return;
  const picker = event.target.closest(".kudos-reaction-picker[open]");
  if (!picker) return;
  picker.open = false;
  picker.querySelector("summary")?.focus();
  event.preventDefault();
});
