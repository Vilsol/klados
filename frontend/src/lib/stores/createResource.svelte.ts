// Global state for the Create Resource dialog.
// Allows the command palette to open it without a resource list page context.

let open = $state(false);
// The context the dialog creates in, pinned when it opens: the active
// context can change while it is open.
let context = $state("");
let gvr = $state<string | undefined>(undefined);

export const createResourceStore = {
  get open() {
    return open;
  },
  set open(v: boolean) {
    open = v;
  },
  get context() {
    return context;
  },
  get gvr() {
    return gvr;
  },
  openDialog(opts: {context: string; gvr?: string}) {
    if (open) {
      return; // it stays with its cluster, and with what was written for it
    }
    context = opts.context;
    gvr = opts.gvr;
    open = true;
  },
  close() {
    open = false;
  },
};
