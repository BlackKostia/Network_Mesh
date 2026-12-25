"use strict";
// "Copy" buttons next to the commands.
for (const b of document.querySelectorAll("[data-done]")) {
  const text = b.textContent;
  b.addEventListener("click", async () => {
    const code = b.previousElementSibling;
    try {
      await navigator.clipboard.writeText(code.textContent);
      b.textContent = b.dataset.done;
      setTimeout(() => { b.textContent = text; }, 2000);
    } catch { getSelection().selectAllChildren(code); }
  });
}
