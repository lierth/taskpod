import "./style.css";
import App from "./App.svelte";
import { mount, unmount } from "svelte";
import { authenticate, installWebRuntime, setWebAppLifecycle } from "./web";

let mountedApp: Record<string, unknown> | null = null;

function mountApp() {
  const target = document.getElementById("app");
  if (!target) return;
  if (mountedApp) {
    void unmount(mountedApp);
    mountedApp = null;
  }
  target.innerHTML = "";
  mountedApp = mount(App, { target });
}

function unmountApp() {
  if (mountedApp) {
    void unmount(mountedApp);
    mountedApp = null;
  }
}

async function bootstrap() {
  if (!window.mygo) {
    setWebAppLifecycle({ mountApp, unmountApp });
    installWebRuntime();
    if (!(await authenticate())) return;
  }
  mountApp();
}

void bootstrap();
