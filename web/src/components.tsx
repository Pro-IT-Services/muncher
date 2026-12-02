import {
  Children,
  cloneElement,
  isValidElement,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { InfoIcon } from "@phosphor-icons/react";
import wordmarkUrl from "./assets/wordmark.svg";
import { t } from "./i18n";

/** The dimmed layer behind a dialog. It is drawn at the page root, so no
 *  bar or page layer can sit on top of it; Escape or a click outside the
 *  dialog closes it, and the page behind does not scroll meanwhile. */
export function Backdrop({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  }, [onClose]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") close.current();
    };
    window.addEventListener("keydown", onKey);
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = overflow;
    };
  }, []);
  return createPortal(
    <div className="modal-backdrop" onClick={(e) => e.target === e.currentTarget && close.current()}>
      {children}
    </div>,
    document.body,
  );
}

type Question = { text: string; resolve: (yes: boolean) => void };
let showQuestion: ((q: Question) => void) | null = null;

/** Asks the viewer to confirm something, in the app's own dialog. The
 *  browser's confirm() is not used: embedded views and browsers that were
 *  told to stop showing dialogs answer it "no" at once, without asking. */
export function ask(text: string): Promise<boolean> {
  return new Promise((resolve) => {
    if (showQuestion) showQuestion({ text, resolve });
    else resolve(window.confirm(text));
  });
}

/** Shows the questions ask() puts, one at a time. Drawn once, in the shell. */
export function AskHost() {
  const [queue, setQueue] = useState<Question[]>([]);
  useEffect(() => {
    showQuestion = (q) => setQueue((list) => [...list, q]);
    return () => {
      showQuestion = null;
    };
  }, []);
  const q = queue[0];
  if (!q) return null;
  const answer = (yes: boolean) => {
    q.resolve(yes);
    setQueue((list) => list.slice(1));
  };
  return (
    <Backdrop onClose={() => answer(false)}>
      <div className="card modal ask" role="alertdialog" aria-modal="true" aria-label={q.text}>
        <p>{q.text}</p>
        <div className="actions">
          <span className="spacer" />
          <button type="button" onClick={() => answer(false)}>
            {t("Cancel")}
          </button>
          <button type="button" className="primary" autoFocus onClick={() => answer(true)}>
            {t("Yes")}
          </button>
        </div>
      </div>
    </Backdrop>
  );
}

/** Closes a menu on Escape or a press outside it (the element ref points at). */
export function useDismiss(ref: RefObject<HTMLElement | null>, open: boolean, onClose: () => void) {
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  }, [onClose]);
  useEffect(() => {
    if (!open) return;
    const press = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) close.current();
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") close.current();
    };
    document.addEventListener("pointerdown", press);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("pointerdown", press);
      document.removeEventListener("keydown", key);
    };
  }, [open, ref]);
}

/** The Muncher wordmark: the bitten M followed by "uncher" (made from
 *  assets/brand). size is the height of the old square logo; the wordmark
 *  is drawn a little lower than that, so its capitals match the text. */
export function Logo({ size = 32 }: { size?: number }) {
  return <img className="logo" src={wordmarkUrl} height={Math.round(size * 0.8)} alt="Muncher" />;
}

/** A labelled form control. The single child input gets an id, so the label
 *  and hint are tied to it for screen readers. */
export function Field(props: { label: string; hint?: ReactNode; children: ReactElement<Record<string, unknown>> }) {
  const id = useId();
  const hintId = `${id}-hint`;
  const child = Children.only(props.children);
  const control = isValidElement(child)
    ? cloneElement(child, { id, "aria-describedby": props.hint ? hintId : undefined })
    : child;
  return (
    <div className="field">
      <label className="field-label" htmlFor={id}>
        {props.label}
      </label>
      {control}
      {props.hint && (
        <span className="field-hint" id={hintId}>
          {props.hint}
        </span>
      )}
    </div>
  );
}

/** What is still missing before an action can be done: say it next to the
 *  button that waits for it, instead of a button that silently does nothing.
 *  Build the list with needs(); disable the button while it is not empty. */
export function Needs({ list }: { list: string[] }) {
  if (list.length === 0) return null;
  return (
    <p className="needs" role="status">
      <InfoIcon aria-hidden />
      {list.join(" ")}
    </p>
  );
}

/** The reasons that apply, in order (false for those that do not). */
export function needs(...reasons: (string | false | null | undefined)[]): string[] {
  return reasons.filter((r): r is string => !!r);
}

export function Alert({ kind = "error", children }: { kind?: "error" | "ok" | "info"; children: ReactNode }) {
  if (!children) return null;
  return (
    <div className={`alert alert-${kind}`} role={kind === "error" ? "alert" : "status"}>
      {children}
    </div>
  );
}
