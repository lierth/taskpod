declare global {
  interface Window {
    mygo?: unknown;
    __TASKPOD_WEB__?: boolean;
  }
}

interface WebAppLifecycle {
  mountApp: () => void;
  unmountApp: () => void;
}

let lifecycle: WebAppLifecycle | null = null;
let loginVisible = false;
let activeEventSource: EventSource | null = null;

function closeEventStream(): void {
  if (activeEventSource) {
    activeEventSource.close();
    activeEventSource = null;
  }
}

export function setWebAppLifecycle(hooks: WebAppLifecycle): void {
  lifecycle = hooks;
}

function requestError(message: string): Error {
  const err = new Error(message);
  err.name = "CallError";
  return err;
}

export function showLogin(message = ""): void {
  closeEventStream();
  lifecycle?.unmountApp();
  const root = document.getElementById("app");
  if (!root) return;

  if (loginVisible) {
    const existingErr = root.querySelector<HTMLElement>(".web-login-error");
    if (existingErr && message) existingErr.textContent = message;
    return;
  }

  loginVisible = true;
  root.innerHTML = "";

  const screen = document.createElement("main");
  screen.className = "web-login-screen";

  const card = document.createElement("form");
  card.className = "web-login-card";

  const brand = document.createElement("div");
  brand.className = "web-login-brand";
  brand.innerHTML = `<svg width="20" height="20" viewBox="0 0 44 44" fill="none" aria-hidden="true"><path fill="currentColor" fill-rule="evenodd" clip-rule="evenodd" d="M 10.5 6 H 33.5 A 4.5 4.5 0 0 1 38 10.5 V 12 A 4.5 4.5 0 0 1 33.5 16.5 H 10.5 A 4.5 4.5 0 0 1 6 12 V 10.5 A 4.5 4.5 0 0 1 10.5 6 Z M 10.5 20 H 12 A 4.5 4.5 0 0 1 16.5 24.5 V 33.5 A 4.5 4.5 0 0 1 12 38 H 10.5 A 4.5 4.5 0 0 1 6 33.5 V 24.5 A 4.5 4.5 0 0 1 10.5 20 Z M 29 20 A 9 9 0 1 0 29 38 A 9 9 0 1 0 29 20 Z M 29 25 A 4 4 0 1 1 29 33 A 4 4 0 1 1 29 25 Z"/></svg>`;
  const title = document.createElement("h1");
  title.textContent = "taskpod";
  brand.append(title);

  const label = document.createElement("label");
  label.htmlFor = "web-login-password";
  label.className = "sr-only";
  label.textContent = "管理密码";

  const input = document.createElement("input");
  input.id = "web-login-password";
  input.type = "password";
  input.autocomplete = "current-password";
  input.placeholder = "管理密码";
  input.required = true;
  input.className = "web-login-input";

  const error = document.createElement("div");
  error.className = "web-login-error";
  error.setAttribute("role", "alert");
  error.textContent = message;

  const button = document.createElement("button");
  button.type = "submit";
  button.className = "web-login-button";
  button.textContent = "登录";

  card.append(brand, label, input, error, button);
  screen.append(card);
  root.append(screen);
  input.focus();

  card.addEventListener("submit", async (event) => {
    event.preventDefault();
    error.textContent = "";
    button.disabled = true;
    try {
      const res = await fetch("/api/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-TaskPod-Request": "1" },
        body: JSON.stringify({ password: input.value }),
      });
      if (res.ok) {
        loginVisible = false;
        if (lifecycle) {
          lifecycle.mountApp();
        } else {
          window.location.reload();
        }
        return;
      }
      const data = await res.json().catch(() => ({}));
      error.textContent = typeof data.error === "string" ? data.error : "登录失败";
      input.select();
    } catch {
      error.textContent = "无法连接服务器";
    } finally {
      button.disabled = false;
    }
  });
}

export async function authenticate(): Promise<boolean> {
  try {
    const res = await fetch("/api/session", { credentials: "same-origin" });
    if (res.ok) {
      const data = await res.json();
      if (data?.authenticated === true) return true;
    }
  } catch {
    // Fall through to login screen.
  }
  showLogin();
  return false;
}

async function invoke(method: string, args: unknown[]): Promise<unknown> {
  if (method === "TaskService.OpenExternalURL") {
    const url = String(args[0] ?? "");
    if (url.startsWith("https://") || url.startsWith("http://")) {
      window.open(url, "_blank", "noopener,noreferrer");
    }
    return null;
  }
  if (method === "TaskService.PickLocalFile" || method === "TaskService.PickAndImportDirectory") {
    throw requestError("网页模式不支持本机文件选择，请直接上传或填写路径");
  }
  const res = await fetch("/api/call", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-TaskPod-Request": "1" },
    body: JSON.stringify({ method, args }),
  });
  if (res.status === 401) {
    showLogin("登录已过期，请重新登录");
    throw requestError("未登录或会话已过期");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw requestError(typeof data.error === "string" ? data.error : `请求失败 (HTTP ${res.status})`);
  }
  return data.result ?? null;
}

export function installWebRuntime(): void {
  window.__TASKPOD_WEB__ = true;
  document.documentElement.dataset.web = "1";
  const listeners = new Map<string, Set<(...args: unknown[]) => void>>();

  const ensureEventStream = () => {
    const stateListeners = listeners.get("stateChanged");
    if (!stateListeners || stateListeners.size === 0) {
      closeEventStream();
      return;
    }
    if (activeEventSource || loginVisible) return;
    const es = new EventSource("/api/events");
    activeEventSource = es;
    es.onmessage = (ev) => {
      const rev = Number(ev.data);
      if (Number.isNaN(rev)) return;
      const set = listeners.get("stateChanged");
      if (!set) return;
      for (const fn of set) {
        try {
          fn(rev);
        } catch {
          // Isolate listener errors.
        }
      }
    };
  };

  window.mygo = {
    call: (method: string, ...args: unknown[]) => invoke(method, args),
    callWith: (method: string, args: unknown[]) => invoke(method, args),
    on: (name: string, listener: (...args: unknown[]) => void) => {
      let set = listeners.get(name);
      if (!set) {
        set = new Set();
        listeners.set(name, set);
      }
      set.add(listener);
      if (name === "stateChanged") ensureEventStream();
      return () => {
        set?.delete(listener);
        if (name === "stateChanged") ensureEventStream();
      };
    },
    once: (name: string, listener: (...args: unknown[]) => void) => {
      let set = listeners.get(name);
      if (!set) {
        set = new Set();
        listeners.set(name, set);
      }
      const wrapped = (...args: unknown[]) => {
        set?.delete(wrapped);
        if (name === "stateChanged") ensureEventStream();
        listener(...args);
      };
      set.add(wrapped);
      if (name === "stateChanged") ensureEventStream();
      return () => {
        set?.delete(wrapped);
        if (name === "stateChanged") ensureEventStream();
      };
    },
    channel: () => ({ onmessage: null, postMessage: () => {}, close: () => {} }),
    source: () => ({ onmessage: null, addEventListener: () => {}, close: () => {} }),
    locale: navigator.language || "zh-CN",
    dir: "ltr",
    window: {
      minimize: async () => {},
      maximize: async () => {},
      unmaximize: async () => {},
      toggleMaximize: async () => {},
      isMaximized: async () => false,
      isMinimized: async () => false,
      toggleFullScreen: async () => {},
      setFullScreen: async () => {},
      isFullScreen: async () => false,
      close: async () => {},
      setTitle: async () => {},
      focus: async () => {},
      isFocused: async () => true,
      setSize: async () => {},
      setPosition: async () => {},
      center: async () => {},
      setAlwaysOnTop: async () => {},
      isAlwaysOnTop: async () => false,
      getBounds: async () => ({ x: 0, y: 0, width: window.innerWidth, height: window.innerHeight }),
    },
  };
}
