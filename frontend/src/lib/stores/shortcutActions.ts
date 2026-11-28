// Global shortcuts that trigger component-local behavior. Components register a
// handler while they can act on it; firing calls only the most recently
// registered one, so the front-most dialog wins over dialogs behind it.
export type ShortcutAction = "focusSearch" | "deleteSelected" | "refreshList" | "confirmDialog";

const handlers = new Map<ShortcutAction, Array<() => void>>();

export function onShortcutAction(action: ShortcutAction, handler: () => void): () => void {
  const list = handlers.get(action) ?? [];
  list.push(handler);
  handlers.set(action, list);
  return () => {
    const i = list.lastIndexOf(handler);
    if (i !== -1) {
      list.splice(i, 1);
    }
  };
}

export function fireShortcutAction(action: ShortcutAction): void {
  handlers.get(action)?.at(-1)?.();
}
