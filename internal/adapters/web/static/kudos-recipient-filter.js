document.addEventListener("input", (event) => {
  const search = event.target.closest("[data-recipient-filter]");
  if (!search) return;
  const query = search.value.trim().toLocaleLowerCase();
  const fieldset = search.closest("fieldset");
  fieldset.querySelectorAll("[data-recipient-name]").forEach((tile) => {
    tile.hidden = !tile.dataset.recipientName.toLocaleLowerCase().includes(query);
  });
});
