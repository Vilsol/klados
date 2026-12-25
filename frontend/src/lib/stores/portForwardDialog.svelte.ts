export interface ForwardTarget {
  context: string;
  gvr: string;
  namespace: string;
  name: string;
  /** 0 when the user has to say which. */
  port: number;
}

/** The app-wide dialog for a forward to an object (GlobalDialogs). */
class PortForwardDialogStore {
  target = $state<ForwardTarget | null>(null);
}

export const portForwardDialogStore = new PortForwardDialogStore();
