import { useEffect, useRef, useState } from "react";
import type { Muncher, SearchResult } from "./api";
import { focusEl, move } from "./nav";
import { Keys, onTv } from "./platform";

// Searching as you type: the server is asked once typing pauses, and answers are kept so going
// Back to a search shows it at once.

/** What the app can open: other kinds (music, books, photos) are left out of results. */
export const watchable = ["movie", "show", "season", "episode"];

const MAX_KEPT = 30;
const answers = new Map<string, SearchResult>();

export function clearSearches() {
  answers.clear();
}

/**
 * The answer for q (in one library, or everywhere). The last answer stays while a new one
 * loads, so results don't blink with every letter.
 */
export function useSearch(api: Muncher, q: string, libraryId?: string) {
  const text = q.trim();
  const key = `${libraryId ?? ""}\n${text}`;
  const [state, setState] = useState<{ key: string; result?: SearchResult; error: string }>(() => ({ key, result: answers.get(key), error: "" }));
  useEffect(() => {
    if (!text) {
      setState({ key, result: undefined, error: "" });
      return;
    }
    const known = answers.get(key);
    if (known) {
      setState({ key, result: known, error: "" });
      return;
    }
    let live = true;
    const t = setTimeout(() => {
      api.search(text, libraryId, libraryId ? 100 : 60).then(
        (r) => {
          answers.set(key, r);
          if (answers.size > MAX_KEPT) answers.delete(answers.keys().next().value as string);
          if (live) setState({ key, result: r, error: "" });
        },
        (e: Error) => {
          if (live) setState((s) => ({ key, result: s.result, error: e.message }));
        },
      );
    }, 300);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [api, key, text, libraryId]);
  return { result: text ? state.result : undefined, waiting: !!text && state.key !== key, error: state.error };
}

/** The TV keyboard's Done key. */
const imeDone = 65376;

/**
 * A search field. Enter on the remote opens the TV's keyboard; its Done goes down to the
 * results. Up and down leave the field like any other item.
 */
export function SearchBox(props: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  focusKey: string;
  className?: string;
  isDefault?: boolean;
  autoFocus?: boolean;
}) {
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (props.autoFocus) requestAnimationFrame(() => focusEl(ref.current));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <div className={`search-box${props.className ? ` ${props.className}` : ""}`}>
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d="M11 4a7 7 0 1 0 0 14a7 7 0 1 0 0-14zM16.5 16.5L21 21" />
      </svg>
      <input
        ref={ref}
        data-focus=""
        data-key={props.focusKey}
        data-default={props.isDefault ? "" : undefined}
        value={props.value}
        placeholder={props.placeholder}
        type="search"
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => props.onChange(e.target.value)}
        onKeyDown={(e) => {
          // On a TV, Enter opens the keyboard; in a browser it is the end of typing.
          if (e.keyCode === imeDone || (e.keyCode === Keys.enter && !onTv)) {
            if (props.value.trim()) move("down");
          }
        }}
      />
    </div>
  );
}
