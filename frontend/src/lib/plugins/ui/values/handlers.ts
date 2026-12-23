import type {Action, Ref, ValueSecret} from "../model";

/**
 * What a value reports to its parent. A value fetches nothing and navigates
 * nowhere itself: without a handler, the matching control is not drawn, or
 * the value draws as text.
 */
export interface ValueHandlers {
  /** The value's onClick (open, navigate, external, copy, dialog, openPanel). */
  onaction?: (action: Action) => void;
  /** Copy text to the clipboard; rejects when it could not. */
  oncopy?: (text: string) => void | Promise<void>;
  /** Open an object: the drawer, or the page when the event asks for it. */
  onopen?: (ref: Ref, event: MouseEvent) => void;
  /** Open an http(s) URL outside the app. */
  onexternal?: (url: string) => void;
  /** Open the list of gvr filtered by the label key=value. */
  onfilter?: (gvr: string, key: string, value: string) => void;
  /** Show more entries of the list k: as many as next says. */
  onmore?: (k: string, next: string) => void;
  /**
   * Fetch a Secret value's base64 data, to show it or only to copy it (PLUGIN_UI.md
   * 4.3.16). It is there only while somebody can see the panel.
   */
  reveal?: (secret: ValueSecret, copy: boolean) => Promise<string>;
}
