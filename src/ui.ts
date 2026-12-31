export const isMac =
  typeof navigator !== "undefined" && /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent);

export function formatError(err: unknown): string {
  const raw = err instanceof Error ? err.message : String(err ?? "");
  return raw.replace(/^CallError:\s*/i, "").trim() || "操作失败";
}

export function shortcutHint(key: string): string {
  return isMac ? `⌘${key}` : `Ctrl+${key}`;
}

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(",");

export function focusTrap(node: HTMLElement) {
  const previous = document.activeElement as HTMLElement | null;

  const getFocusable = () =>
    Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
      (el) => el.offsetParent !== null || el === document.activeElement,
    );

  // Move initial focus inside dialog/drawer on next frame so mount animations stay smooth.
  const raf = requestAnimationFrame(() => {
    if (!node.contains(document.activeElement)) {
      const list = getFocusable();
      const preferred =
        list.find((el) => el.matches('input, textarea, select')) ?? list[0] ?? node;
      preferred?.focus?.({ preventScroll: true });
    }
  });

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== "Tab") return;
    const list = getFocusable();
    if (list.length === 0) {
      e.preventDefault();
      return;
    }
    const first = list[0];
    const last = list[list.length - 1];
    if (!first || !last) return;
    if (e.shiftKey) {
      if (document.activeElement === first || !node.contains(document.activeElement)) {
        e.preventDefault();
        last.focus();
      }
    } else if (document.activeElement === last || !node.contains(document.activeElement)) {
      e.preventDefault();
      first.focus();
    }
  };

  node.addEventListener("keydown", onKeyDown);

  return {
    destroy() {
      cancelAnimationFrame(raf);
      node.removeEventListener("keydown", onKeyDown);
      if (previous && document.contains(previous)) {
        previous.focus({ preventScroll: true });
      }
    },
  };
}

export function handleEditorTab(
  e: KeyboardEvent,
  getValue: () => string,
  setValue: (next: string) => void,
) {
  if (e.key !== "Tab" || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return;
  const target = e.currentTarget as HTMLTextAreaElement | null;
  if (!target) return;
  e.preventDefault();
  const start = target.selectionStart ?? 0;
  const end = target.selectionEnd ?? start;
  const val = getValue();
  const next = val.slice(0, start) + "  " + val.slice(end);
  setValue(next);
  requestAnimationFrame(() => {
    target.selectionStart = target.selectionEnd = start + 2;
  });
}
