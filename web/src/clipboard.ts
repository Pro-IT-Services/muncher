/**
 * Copies text to the clipboard. Browsers offer navigator.clipboard only on
 * HTTPS and localhost, so a server opened at a plain-HTTP address on the home
 * network (http://192.168.1.5:8585) falls back to the older copy command.
 * Resolves false when neither works; the caller then shows the text selected,
 * for the person to copy.
 */
export async function copyText(text: string): Promise<boolean> {
  if (window.isSecureContext && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Refused (no permission, document not focused): try the old way.
    }
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.top = "0";
  area.style.left = "0";
  area.style.opacity = "0";
  // In full screen only the full-screen element can take focus.
  const parent = document.fullscreenElement ?? document.body;
  const before = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  parent.appendChild(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  area.remove();
  before?.focus();
  return ok;
}

/** Selects the text of an element, so Ctrl+C copies it when copying failed. */
export function selectText(el: Element | null) {
  if (!el) return;
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
    el.focus();
    el.select();
    return;
  }
  const range = document.createRange();
  range.selectNodeContents(el);
  const sel = window.getSelection();
  sel?.removeAllRanges();
  sel?.addRange(range);
}
