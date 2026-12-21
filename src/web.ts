declare global {
  interface Window {
    mygo?: unknown;
    __TASKPOD_WEB__?: boolean;
  }
}

function requestError(message: string): Error {
  const err = new Error(message);
  err.name = "CallError";
  return err;
}

export function showLogin(message = ""): void {
  const root = document.getElementById("app");
  if (!root) return;
  root.innerHTML = "";
  const screen = document.createElement("div");
  screen.className = "web-login-screen";
  const card = document.createElement("form");
  card.className = "web-login-card";
  const title = document.createElement("h1");
  title.textContent = "TaskPod";
  const hint = document.createElement("p");
  hint.className = "web-login-hint";
  hint.textContent = "请输入管理密码";
  const input = document.createElement("input");
  input.type = "password";
  input.autocomplete = "current-password";
  input.placeholder = "管理密码";
  input.required = true;
  input.className = "web-login-input";
  const error = document.createElement("div");
  error.className = "web-login-error";
  error.textContent = message;
  const button = document.createElement("button");
  button.type = "submit";
  button.className = "web-login-button";
  button.textContent = "登录";
  card.append(title, hint, input, error, button);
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
        window.location.reload();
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
    throw requestError("网页部署不支持本机文件选择窗口，请使用上传导入或填写服务器路径");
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
  const listeners = new Map<string, Set<(...args: unknown[]) => void>>();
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
      return () => set?.delete(listener);
    },
    once: (name: string, listener: (...args: unknown[]) => void) => {
      const set = listeners.get(name);
      if (!set) return () => {};
      set.add(listener);
      return () => set.delete(listener);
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
