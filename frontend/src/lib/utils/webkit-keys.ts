// The keys that WebKitGTK treats otherwise than the browsers do. main.ts imports it before
// everything that listens for keys.

// Shift+Tab is "Unidentified" there, as GDK has a keysym of its own for it (ISO_Left_Tab).
window.addEventListener(
  "keydown",
  (e) => {
    if (e.key === "Unidentified" && e.code === "Tab") {
      Object.defineProperty(e, "key", {value: "Tab"});
    }
  },
  true,
);

// It doesn't wire Ctrl+Z/Y to undo/redo for native inputs.
window.addEventListener("keydown", (e) => {
  const el = document.activeElement;
  if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)) {
    return;
  }
  if (e.ctrlKey && !e.altKey && !e.metaKey) {
    // With Shift, or Caps Lock, the letter is a capital.
    const key = e.key.toLowerCase();
    if (key === "z" && !e.shiftKey) {
      e.preventDefault();
      document.execCommand("undo");
    } else if (key === "z" || key === "y") {
      e.preventDefault();
      document.execCommand("redo");
    }
  }
});
