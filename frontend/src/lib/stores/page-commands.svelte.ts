// What the page on screen offers in the command palette.
export interface PageCommand {
  id: string;
  label: string;
  /** Runs once the palette is gone, so it may give the keyboard to something. */
  run: () => void;
}

let offered = $state.raw<(() => PageCommand[])[]>([]);

/** Offers them until the function that it returns is called. */
export function offerCommands(commands: () => PageCommand[]): () => void {
  offered = [...offered, commands];
  return () => {
    offered = offered.filter((c) => c !== commands);
  };
}

export function pageCommands(): PageCommand[] {
  return offered.flatMap((commands) => commands());
}
