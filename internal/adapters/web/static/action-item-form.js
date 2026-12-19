(() => {
  document.body.addEventListener("keydown", event => {
    if (event.key !== "Enter" || (!event.ctrlKey && !event.metaKey)) return;
    if (!event.target.matches(".action-item-create-form textarea, .action-item-edit-form textarea")) return;
    event.preventDefault();
    event.target.form.requestSubmit();
  });

  document.body.addEventListener("htmx:afterRequest", event => {
    const form = event.detail.elt;
    if (!form?.matches(".action-item-create-form") || event.detail.xhr.status !== 204) return;
    form.querySelector('textarea[name="body"]').value = "";
    form.querySelector('select[name="responsible_member_id"]').value = "";
  });
})();
