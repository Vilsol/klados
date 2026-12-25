// Pop-out panels: desktop mode opens a real OS window via the WindowService
// RPC (exactly the pre-split behaviour: focus-if-exists, panel:closed on
// close); the web build falls back to a browser window. Cross-window
// coordination (panel:init/ready/pop-in/closed) rides the event hub in both.

import { window as windowSvc } from "$lib/transport/clients";
import { Code, ConnectError } from "@connectrpc/connect";
import { Events } from "@wailsio/runtime";

// Browser-mode panel windows, kept so pop-in can close the one it opened.
const browserPanels = new Map();

function openBrowserPanel(panelID: string, title: string) {
    const url = new URL(globalThis.location.href);
    url.search = `?panel=${encodeURIComponent(panelID)}`;
    const win = globalThis.open(url.toString(), `klados-panel-${panelID}`, "width=1000,height=600");
    if (!win) {
        throw new Error("the browser blocked it");
    }
    win.document.title = title || "Klados";
    browserPanels.set(panelID, win);
    const watch = setInterval(() => {
        if (browserPanels.get(panelID) !== win) {
            clearInterval(watch);
        } else if (win.closed) {
            clearInterval(watch);
            browserPanels.delete(panelID);
            Events.Emit("panel:closed", panelID);
        }
    }, 1000);
}

function closeBrowserPanel(panelID: string) {
    const win = browserPanels.get(panelID);
    browserPanels.delete(panelID);
    if (win && !win.closed) {
        win.close();
    }
}

export function OpenPanelWindow(panelID: string, title: string) {
    return windowSvc
        .openPanelWindow({ panelId: panelID, title })
        .then(() => undefined)
        .catch((err) => {
            if (err instanceof ConnectError && err.code === Code.Unimplemented) {
                openBrowserPanel(panelID, title);
                return;
            }
            throw err;
        });
}

export function ClosePanelWindow(panelID: string) {
    return windowSvc
        .closePanelWindow({ panelId: panelID })
        .then(() => undefined)
        .catch((err) => {
            if (err instanceof ConnectError && err.code === Code.Unimplemented) {
                closeBrowserPanel(panelID);
                return;
            }
            throw err;
        });
}
