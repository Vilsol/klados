let open = $state(false);
// The context the dialog applies to, pinned when it opens: the active
// context can change while it is open.
let context = $state("");

export const applyManifestStore = {
  get open() {
    return open;
  },
  set open(v: boolean) {
    open = v;
  },
  get context() {
    return context;
  },
  openDialog(opts: {context: string}) {
    if (open) {
      return; // it stays with its cluster, and with what was written for it
    }
    context = opts.context;
    open = true;
  },
  close() {
    open = false;
  },
};
