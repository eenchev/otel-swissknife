// The in-app dialogs that replace the native confirm, prompt and alert
// popups of the browser. askConfirm, askText and tell return a promise; the
// one DialogHost of the app (in app.tsx) shows the dialog over a dimmed page.
// Esc or a click on the dimmed page cancels. Enter confirms.
import type { JSX } from "preact";
import type { RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";

interface Ask {
  title: string;
  text?: string;
  /** The label of the main button, such as Send or Delete. */
  ok: string;
  /** Cancel is not shown for a message (tell). */
  cancel: boolean;
  danger?: boolean;
  /** A text field, for askText. */
  field?: { label: string; value: string };
  done: (v: string | null) => void;
}

let show: ((a: Ask | null) => void) | null = null;
const queue: Ask[] = [];

function open(a: Omit<Ask, "done">): Promise<string | null> {
  return new Promise((resolve) => {
    queue.push({ ...a, done: resolve });
    if (queue.length === 1) {
      show?.(queue[0] ?? null);
    }
  });
}

/** askConfirm asks a yes or no question. It is true for the main button. */
export async function askConfirm(o: {
  title: string;
  text?: string;
  ok: string;
  danger?: boolean;
}): Promise<boolean> {
  return (await open({ ...o, cancel: true })) !== null;
}

/** askText asks for one line of text. It is null when cancelled or empty. */
export async function askText(o: {
  title: string;
  label: string;
  ok: string;
}): Promise<string | null> {
  const v = await open({
    title: o.title,
    ok: o.ok,
    cancel: true,
    field: { label: o.label, value: "" },
  });
  return v ? v.trim() || null : null;
}

/** tell shows a message with one OK button. */
export async function tell(o: { title: string; text: string }): Promise<void> {
  await open({ ...o, ok: "OK", cancel: false });
}

function close(v: string | null): void {
  const a = queue.shift();
  a?.done(v);
  show?.(queue[0] ?? null);
}

/** DialogHost shows the open dialog. The app has one. */
export function DialogHost(): JSX.Element | null {
  const [a, setA] = useState<Ask | null>(null);
  const [value, setValue] = useState("");
  const okRef = useRef<HTMLButtonElement>(null);
  const fieldRef = useRef<HTMLInputElement>(null);
  const backRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    show = (next) => {
      setA(next);
      setValue(next?.field?.value ?? "");
    };
    show(queue[0] ?? null);
    return () => {
      show = null;
    };
  }, []);
  useEffect(() => {
    if (!a) {
      backRef.current?.focus();
      return;
    }
    backRef.current = document.activeElement as HTMLElement | null;
    (fieldRef.current ?? okRef.current)?.focus();
  }, [a]);
  if (!a) {
    return null;
  }
  return <DialogBox a={a} value={value} setValue={setValue} okRef={okRef} fieldRef={fieldRef} />;
}

function DialogBox(props: {
  a: Ask;
  value: string;
  setValue: (v: string) => void;
  okRef: RefObject<HTMLButtonElement | null>;
  fieldRef: RefObject<HTMLInputElement | null>;
}): JSX.Element {
  const { a, value, setValue, okRef, fieldRef } = props;
  const ok = (): void => {
    close(a.field ? value : "ok");
  };
  return (
    <div
      class="dialog-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) {
          close(null);
        }
      }}
    >
      <div
        class="dialog"
        role={a.cancel ? "dialog" : "alertdialog"}
        aria-modal="true"
        aria-labelledby="dialog-title"
        aria-describedby={a.text ? "dialog-text" : undefined}
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.stopPropagation();
            close(null);
          } else if (e.key === "Enter" && (e.target as HTMLElement).tagName !== "BUTTON") {
            e.preventDefault();
            ok();
          } else if (e.key === "Tab") {
            trapTab(e);
          }
        }}
      >
        <h2 id="dialog-title">{a.title}</h2>
        {a.text && <p id="dialog-text">{a.text}</p>}
        {a.field && (
          <label class="field">
            <span>{a.field.label}</span>
            <input
              ref={fieldRef}
              value={value}
              onInput={(e) => {
                setValue(e.currentTarget.value);
              }}
            />
          </label>
        )}
        <div class="dialog-actions">
          {a.cancel && (
            <button
              type="button"
              onClick={() => {
                close(null);
              }}
            >
              Cancel
            </button>
          )}
          <button
            ref={okRef}
            type="button"
            class={a.danger ? "danger" : "primary"}
            disabled={!!a.field && !value.trim()}
            onClick={ok}
          >
            {a.ok}
          </button>
        </div>
      </div>
    </div>
  );
}

// trapTab keeps the focus in the dialog.
function trapTab(e: KeyboardEvent): void {
  const box = e.currentTarget as HTMLElement;
  const all = [...box.querySelectorAll<HTMLElement>("input, button:not([disabled])")];
  const first = all[0];
  const last = all[all.length - 1];
  if (e.shiftKey && document.activeElement === first) {
    e.preventDefault();
    last?.focus();
  } else if (!e.shiftKey && document.activeElement === last) {
    e.preventDefault();
    first?.focus();
  }
}
