// Muncher's pages inside the official Jellyfin phone app, which shows the
// server's web interface in its own web view (the Jellyfin port sends it
// here). The app adds window.NativeShell with a few native functions, and
// calls window.NavigationHelper.goBack() when the phone's back button is
// pressed. Elsewhere none of this is present and nothing changes.

type NativeShell = {
  enableFullscreen?: () => void;
  disableFullscreen?: () => void;
  exit?: () => void;
};

const shell = (): NativeShell | undefined => (window as unknown as { NativeShell?: NativeShell }).NativeShell;

/** Whether the page runs inside an app that does full screen itself. */
export const hasNativeFullscreen = () => typeof shell()?.enableFullscreen === "function";

/** Full screen through the app: system bars hidden, the phone turned to
 *  landscape (the browser's own full screen does not work in its web view). */
export function setNativeFullscreen(on: boolean) {
  const s = shell();
  if (on) s?.enableFullscreen?.();
  else s?.disableFullscreen?.();
}

/** The phone's back button: back a page, and out of the app from the start
 *  page. */
export function installBackButton() {
  (window as unknown as { NavigationHelper: { goBack: () => void } }).NavigationHelper = {
    goBack() {
      if (window.location.pathname !== "/" && history.length > 1) history.back();
      else shell()?.exit?.();
    },
  };
}
