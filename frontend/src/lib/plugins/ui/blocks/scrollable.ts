/** Lets the keyboard reach a scroller, and only while it has something to scroll. */
export function scrollable(el: HTMLElement): () => void {
  const update = () => {
    if (el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight) {
      el.tabIndex = 0;
    } else {
      el.removeAttribute("tabindex");
    }
  };
  const observer = new ResizeObserver(update);
  observer.observe(el);
  for (const child of el.children) {
    observer.observe(child);
  }
  return () => observer.disconnect();
}
