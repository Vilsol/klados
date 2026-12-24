export const SIDEBAR_MIN_WIDTH = 180;
export const SIDEBAR_MAX_WIDTH = 480;
export const SIDEBAR_DEFAULT_WIDTH = 240;

function clampSidebarWidth(n: number): number {
  if (!Number.isFinite(n)) return SIDEBAR_DEFAULT_WIDTH;
  return Math.min(SIDEBAR_MAX_WIDTH, Math.max(SIDEBAR_MIN_WIDTH, Math.round(n)));
}

class SessionStore {
  sidebarCollapsed = $state(false);
  terminalFontSize = $state(13);
  sidebarWidth = $state(SIDEBAR_DEFAULT_WIDTH);

  toggleSidebar() {
    this.sidebarCollapsed = !this.sidebarCollapsed;
  }

  setSidebarWidth(width: number) {
    this.sidebarWidth = clampSidebarWidth(width);
  }

  resetSidebarWidth() {
    this.sidebarWidth = SIDEBAR_DEFAULT_WIDTH;
  }

  restore(sidebarCollapsed: boolean, terminalFontSize?: number, sidebarWidth?: number) {
    this.sidebarCollapsed = sidebarCollapsed;
    this.terminalFontSize = terminalFontSize ?? 13;
    this.sidebarWidth = clampSidebarWidth(sidebarWidth ?? SIDEBAR_DEFAULT_WIDTH);
  }
}

export const sessionStore = new SessionStore();
