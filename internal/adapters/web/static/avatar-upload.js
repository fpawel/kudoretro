document.addEventListener("DOMContentLoaded", () => {
  const input = document.getElementById("profile-avatar-file");
  const preview = document.getElementById("profile-avatar-preview");
  if (!input || !preview) return;

  input.addEventListener("change", async () => {
    const source = input.files && input.files[0];
    if (!source) return;
    let previewURL = URL.createObjectURL(source);
    try {
      const bitmap = await createImageBitmap(source, { imageOrientation: "from-image" });
      const scale = Math.min(1, 512 / Math.max(bitmap.width, bitmap.height));
      const canvas = document.createElement("canvas");
      canvas.width = Math.max(1, Math.round(bitmap.width * scale));
      canvas.height = Math.max(1, Math.round(bitmap.height * scale));
      canvas.getContext("2d").drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      bitmap.close();
      const jpeg = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.9));
      if (jpeg) {
        const compressed = new File([jpeg], source.name.replace(/\.[^.]+$/, "") + ".jpg", { type: "image/jpeg" });
        const transfer = new DataTransfer();
        transfer.items.add(compressed);
        input.files = transfer.files;
        previewURL = URL.createObjectURL(compressed);
      }
    } catch (_) {
      // Исходный файл останется в форме, сервер всё равно проверит и перекодирует его.
    }
    const image = document.createElement("img");
    image.className = "member-avatar member-avatar--md";
    image.alt = "Предпросмотр фото профиля";
    image.src = previewURL;
    preview.replaceChildren(image);
  });
});
