export const isMac =
  typeof navigator !== "undefined" && /mac|iphone|ipad|ipod/i.test(navigator.platform || navigator.userAgent);

export function formatError(err: unknown): string {
  const raw = err instanceof Error ? err.message : String(err ?? "");
  return raw.replace(/^CallError:\s*/i, "").trim() || "操作失败";
}

export function shortcutHint(key: string): string {
  return isMac ? `⌘${key}` : `Ctrl+${key}`;
}

export function portal(node: HTMLElement) {
  document.body.appendChild(node);
  return {
    destroy() {
      node.remove();
    },
  };
}

export async function copyText(text: string): Promise<boolean> {
  if (!text) return false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fallback below.
  }
  try {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    ta.style.pointerEvents = "none";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export type TooltipInput =
  | string
  | { text: string; shortcut?: string; position?: "top" | "bottom" }
  | null
  | undefined;

let tipEl: HTMLDivElement | null = null;
let tipOwner: HTMLElement | null = null;
let tipTimer: ReturnType<typeof setTimeout> | null = null;

function ensureTooltipEl(): HTMLDivElement {
  if (!tipEl) {
    tipEl = document.createElement("div");
    tipEl.className = "tp-tooltip";
    tipEl.setAttribute("role", "tooltip");
    document.body.appendChild(tipEl);
  }
  return tipEl;
}

export function hideTooltip() {
  if (tipTimer) {
    clearTimeout(tipTimer);
    tipTimer = null;
  }
  tipOwner = null;
  if (tipEl) {
    tipEl.classList.remove("visible");
  }
}

function normalizeTooltip(input: TooltipInput): { text: string; shortcut: string; position: "top" | "bottom" } | null {
  if (!input) return null;
  if (typeof input === "string") {
    const t = input.trim();
    return t ? { text: t, shortcut: "", position: "bottom" } : null;
  }
  const t = input.text?.trim() || "";
  if (!t) return null;
  return { text: t, shortcut: input.shortcut || "", position: input.position || "bottom" };
}

function showTooltipFor(node: HTMLElement, data: { text: string; shortcut: string; position: "top" | "bottom" }) {
  const el = ensureTooltipEl();
  el.textContent = "";
  const span = document.createElement("span");
  span.className = "tp-tooltip-text";
  span.textContent = data.text;
  el.appendChild(span);
  if (data.shortcut) {
    const kbd = document.createElement("kbd");
    kbd.className = "tp-kbd";
    kbd.textContent = data.shortcut;
    el.appendChild(kbd);
  }

  el.classList.remove("visible");
  el.style.left = "-9999px";
  el.style.top = "-9999px";

  const rect = node.getBoundingClientRect();
  const tipRect = el.getBoundingClientRect();
  const pad = 8;
  const gap = 6;

  let top = data.position === "top" ? rect.top - tipRect.height - gap : rect.bottom + gap;
  if (data.position === "bottom" && top + tipRect.height > window.innerHeight - pad) {
    top = rect.top - tipRect.height - gap;
  } else if (data.position === "top" && top < pad) {
    top = rect.bottom + gap;
  }
  let left = rect.left + rect.width / 2 - tipRect.width / 2;
  left = Math.max(pad, Math.min(left, window.innerWidth - tipRect.width - pad));
  top = Math.max(pad, Math.min(top, window.innerHeight - tipRect.height - pad));

  el.style.left = `${Math.round(left)}px`;
  el.style.top = `${Math.round(top)}px`;
  tipOwner = node;
  requestAnimationFrame(() => {
    if (tipOwner === node && tipEl) {
      tipEl.classList.add("visible");
    }
  });
}

export function tooltip(node: HTMLElement, input: TooltipInput) {
  let current = normalizeTooltip(input);

  const scheduleShow = (delay: number) => {
    if (!current) return;
    if (tipTimer) clearTimeout(tipTimer);
    const data = current;
    tipTimer = setTimeout(() => {
      tipTimer = null;
      if (document.contains(node)) {
        showTooltipFor(node, data);
      }
    }, delay);
  };

  const onEnter = () => scheduleShow(240);
  const onFocus = () => {
    if (node.matches(":focus-visible")) scheduleShow(120);
  };
  const onLeave = () => {
    if (tipOwner === node || tipTimer) hideTooltip();
  };

  node.addEventListener("mouseenter", onEnter);
  node.addEventListener("mouseleave", onLeave);
  node.addEventListener("mousedown", onLeave);
  node.addEventListener("focus", onFocus);
  node.addEventListener("blur", onLeave);

  return {
    update(next: TooltipInput) {
      current = normalizeTooltip(next);
      if (!current && tipOwner === node) {
        hideTooltip();
      } else if (current && tipOwner === node) {
        showTooltipFor(node, current);
      }
    },
    destroy() {
      if (tipOwner === node) hideTooltip();
      node.removeEventListener("mouseenter", onEnter);
      node.removeEventListener("mouseleave", onLeave);
      node.removeEventListener("mousedown", onLeave);
      node.removeEventListener("focus", onFocus);
      node.removeEventListener("blur", onLeave);
    },
  };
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
