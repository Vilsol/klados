import {Browser} from "@wailsio/runtime";
import {notificationStore} from "$lib/stores/notification.svelte";
import {Code, rpcCode} from "$lib/transport/errors";
import {serverMessage} from "$lib/utils/errors";

/**
 * Opens a link in the system browser and reports a failure as a toast with
 * the server's reason (it opens only http/https links without credentials).
 * The toast leaves the link out: it may hold credentials.
 */
export async function openLink(url: string): Promise<void> {
  try {
    await Browser.OpenURL(url);
  } catch (e) {
    const title = rpcCode(e) === Code.InvalidArgument ? "The link was refused" : "Could not open the link";
    notificationStore.error(title, serverMessage(e));
  }
}
