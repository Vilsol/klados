export interface ForwardTarget {
  context: string;
  gvr: string;
  namespace: string;
  name: string;
  port: number;
}

/** The app-wide dialog for a forward to a port that is known (GlobalDialogs). */
class PortForwardDialogStore {
  target = $state<ForwardTarget | null>(null);
}

export const portForwardDialogStore = new PortForwardDialogStore();
