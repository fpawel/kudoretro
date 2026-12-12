(() => {
  let pendingCreate = null;
  let scrollBeforeUpdate = null;
  let scrollToNewest = false;

  const captureListScroll = () => document.querySelector("#retro-action-items .retro-action-item-list")?.scrollTop ?? 0;

  document.body.addEventListener("keydown", event => {
    if (event.key !== "Enter" || (!event.ctrlKey && !event.metaKey)) return;
    if (!event.target.matches(".action-item-create-form textarea, .action-item-edit-form textarea")) return;
    event.preventDefault();
    event.target.form.requestSubmit();
  });

  document.body.addEventListener("htmx:beforeRequest", event => {
    const { elt, pathInfo } = event.detail;
    if (elt?.matches(".action-item-create-form")) {
      pendingCreate = new Set([...document.querySelectorAll('#retro-action-items input[name="action_item_id"]')].map(input => input.value));
      scrollBeforeUpdate = captureListScroll();
      return;
    }

    if (pathInfo?.requestPath?.endsWith("/fragment")) {
      scrollBeforeUpdate = captureListScroll();
    }
  });

  document.body.addEventListener("htmx:oobBeforeSwap", event => {
    if (event.detail.target?.id === "retro-action-items") {
      scrollBeforeUpdate = captureListScroll();
    }
  });

  document.body.addEventListener("htmx:afterRequest", event => {
    const form = event.detail.elt;
    if (form?.matches(".action-item-create-form")) {
      if (event.detail.xhr.status === 204) {
        form.querySelector('textarea[name="body"]').value = "";
        form.querySelector('select[name="responsible_member_id"]').value = "";
      } else {
        pendingCreate = null;
      }
    }

    if (event.detail.pathInfo?.requestPath?.endsWith("/fragment") && scrollBeforeUpdate !== null) {
      const list = document.querySelector("#retro-action-items .retro-action-item-list");
      if (list) {
        list.scrollTop = scrollToNewest ? list.scrollHeight : scrollBeforeUpdate;
      }
      scrollBeforeUpdate = null;
      scrollToNewest = false;
    }
  });

  document.body.addEventListener("htmx:oobAfterSwap", event => {
    if (event.detail.target?.id !== "retro-action-items" && event.target?.id !== "retro-action-items") return;

    const list = document.querySelector("#retro-action-items .retro-action-item-list");
    const currentIDs = [...(list?.querySelectorAll('input[name="action_item_id"]') ?? [])].map(input => input.value);
    const wasAdded = pendingCreate && currentIDs.some(id => !pendingCreate.has(id));

    if (list) {
      if (wasAdded) {
        list.scrollTop = list.scrollHeight;
        pendingCreate = null;
        scrollToNewest = true;
      } else if (scrollBeforeUpdate !== null) {
        list.scrollTop = scrollBeforeUpdate;
      }
    }
  });
})();
