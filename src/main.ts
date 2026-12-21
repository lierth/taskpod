import "./style.css";
import App from "./App.svelte";
import { mount } from "svelte";
import { authenticate, installWebRuntime } from "./web";

async function bootstrap() {
  if (!window.mygo) {
    installWebRuntime();
    if (!(await authenticate())) return;
  }
  mount(App, { target: document.getElementById("app")! });
}

void bootstrap();
