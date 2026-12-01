import { Children, cloneElement, isValidElement, useId, type ReactElement, type ReactNode } from "react";

export function Logo({ size = 32 }: { size?: number }) {
  return (
    <span className="logo">
      <img src="/favicon.svg" width={size} height={size} alt="" />
      <span className="logo-word">Muncher</span>
    </span>
  );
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

export function Alert({ kind = "error", children }: { kind?: "error" | "ok" | "info"; children: ReactNode }) {
  if (!children) return null;
  return (
    <div className={`alert alert-${kind}`} role={kind === "error" ? "alert" : "status"}>
      {children}
    </div>
  );
}
