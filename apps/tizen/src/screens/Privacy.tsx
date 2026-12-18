import { useCallback, useEffect, useRef, useState } from "react";
import policy from "../../../../site/privacy.html?raw";
import { focusEl, restoreFocus, useKeys } from "../nav";
import { Keys } from "../platform";

// The privacy policy, readable on the TV without a network: the website's page
// (site/privacy.html), taken into the app when it is built, so there is one text to maintain.

export const PRIVACY_URL = "https://pro-it-services.github.io/muncher/privacy.html";

type Block = { kind: "heading" | "text" | "item"; text: string } | { kind: "table"; head: string[]; rows: string[][] };

const words = (el: Element) => (el.textContent ?? "").replace(/\s+/g, " ").trim();

/** The page's headings, paragraphs, lists and tables, in order; its contents list is left out. */
function blocksOf(html: string): Block[] {
  const root = new DOMParser().parseFromString(html, "text/html").querySelector(".doc .wrap");
  const out: Block[] = [];
  const cells = (row: Element) => Array.prototype.map.call(row.children, words) as string[];
  const walk = (el: Element) => {
    if (el.tagName === "H1" || el.classList.contains("toc")) return;
    if (el.tagName === "H2" || el.tagName === "H3") out.push({ kind: "heading", text: words(el) });
    else if (el.tagName === "P") out.push({ kind: "text", text: words(el) });
    else if (el.tagName === "LI") out.push({ kind: "item", text: words(el) });
    else if (el.tagName === "TABLE") {
      const rows = Array.prototype.map.call(el.querySelectorAll("tr"), cells) as string[][];
      out.push({ kind: "table", head: rows[0] ?? [], rows: rows.slice(1) });
    } else Array.prototype.forEach.call(el.children, walk);
  };
  if (root) Array.prototype.forEach.call(root.children, walk);
  return out;
}

/** Covers the screen it is opened from; Up and Down scroll, Back or Close goes back to it. */
export function PrivacyPolicy({ onClose }: { onClose: () => void }) {
  const [blocks] = useState(() => blocksOf(policy));
  const [opener] = useState(() => document.activeElement as HTMLElement | null);
  const text = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const frame = requestAnimationFrame(() => restoreFocus(undefined, document.querySelector(".policy") ?? document));
    return () => {
      cancelAnimationFrame(frame);
      requestAnimationFrame(() => opener && opener.isConnected && focusEl(opener));
    };
  }, [opener]);
  useKeys(
    useCallback(
      (code: number) => {
        if (code === Keys.up || code === Keys.down) {
          if (text.current) text.current.scrollTop += code === Keys.down ? 260 : -260;
          return true;
        }
        if (code === Keys.back || code === Keys.escape || code === Keys.backspace) {
          onClose();
          return true;
        }
        return false;
      },
      [onClose],
    ),
  );
  return (
    <div className="policy" data-trap="">
      <div className="policy-head">
        <div>
          <h1 className="page-heading">Privacy policy</h1>
          <p className="caption">Up and Down scroll. Also at {PRIVACY_URL.replace("https://", "")}</p>
        </div>
        <div className="btn" data-focus="" data-default="" tabIndex={-1} onClick={onClose}>
          Close
        </div>
      </div>
      <div className="policy-text" ref={text}>
        {blocks.map((b, i) =>
          b.kind === "heading" ? (
            <h2 key={i}>{b.text}</h2>
          ) : b.kind === "table" ? (
            <table key={i}>
              <thead>
                <tr>{b.head.map((c, j) => <th key={j}>{c}</th>)}</tr>
              </thead>
              <tbody>
                {b.rows.map((r, j) => (
                  <tr key={j}>{r.map((c, k) => <td key={k}>{c}</td>)}</tr>
                ))}
              </tbody>
            </table>
          ) : (
            <p key={i} className={b.kind === "item" ? "item" : undefined}>{b.text}</p>
          ),
        )}
      </div>
    </div>
  );
}
