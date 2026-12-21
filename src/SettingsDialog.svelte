<script lang="ts">
  import { createEventDispatcher, onMount } from "svelte";
  import Icons from "./Icons.svelte";
  import { TaskService, type AppSettings, type RuntimeInfo, type SystemProxyInfo } from "./mygo";

  export let settings: AppSettings;
  export let initialTab: "notify" | "proxy" | "general" = "general";

  const dispatch = createEventDispatcher<{
    close: void;
    saved: AppSettings;
    previewTheme: string;
    checkUpdate: void;
  }>();

  const tabs = [
    { id: "general", label: "常规与运行", icon: "settings" },
    { id: "notify", label: "通知渠道", icon: "bell" },
    { id: "proxy", label: "网络代理", icon: "globe" },
  ] as const;
  const themes = [
    { id: "system", label: "跟随系统" },
    { id: "light", label: "浅色" },
    { id: "dark", label: "深色" },
  ] as const;

  const webMode = typeof window !== "undefined" && window.__TASKPOD_WEB__ === true;

  let tab: "notify" | "proxy" | "general" = initialTab;
  let form: AppSettings = { ...settings };
  let baseline = JSON.stringify(settings);
  let appVersion = "1.1.1";
  let detected: RuntimeInfo = { shell: "/bin/zsh", python: "", uv: "" };
  let systemProxy: SystemProxyInfo | null = null;
  let loadingProxy = false;

  let showTgToken = false;
  let showBarkKey = false;
  let showWebhookSecret = false;
  let showEmailPass = false;
  let showProxyPass = false;

  let busy = false;
  let testingChannel = "";
  let message = "";
  let isError = false;

  $: isDirty = JSON.stringify(form) !== baseline;

  onMount(() => {
    Promise.all([
      TaskService.getSettings(),
      TaskService.getAppVersion(),
      TaskService.detectRuntimes(),
      TaskService.getSystemProxy(),
    ])
      .then(([cfg, ver, rt, sysProxy]) => {
        form = { ...cfg };
        baseline = JSON.stringify(cfg);
        appVersion = ver;
        detected = rt;
        systemProxy = sysProxy;
      })
      .catch(() => {});

    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        if (!busy && isDirty) saveAll();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  function showMsg(text: string, err = false) {
    message = text;
    isError = err;
  }

  function setTheme(next: "system" | "light" | "dark") {
    form.theme = next;
    dispatch("previewTheme", next);
  }

  async function refreshSystemProxy() {
    loadingProxy = true;
    try {
      systemProxy = await TaskService.getSystemProxy();
    } catch {
      // Ignore transient errors.
    } finally {
      loadingProxy = false;
    }
  }

  async function saveAll(): Promise<boolean> {
    busy = true;
    showMsg("");
    try {
      const updated = await TaskService.updateSettings({
        ...form,
        defaultShell: form.defaultShell.trim(),
        defaultPython: form.defaultPython.trim(),
        extraPath: form.extraPath.trim(),
        telegramBotToken: form.telegramBotToken.trim(),
        telegramChatId: form.telegramChatId.trim(),
        barkServerUrl: form.barkServerUrl.trim(),
        barkKey: form.barkKey.trim(),
        webhookUrl: form.webhookUrl.trim(),
        webhookSecret: form.webhookSecret.trim(),
        webhookHeaders: form.webhookHeaders.trim(),
        emailSmtpHost: form.emailSmtpHost.trim(),
        emailSmtpPort: Number(form.emailSmtpPort) || 465,
        emailUsername: form.emailUsername.trim(),
        emailPassword: form.emailPassword,
        emailFrom: form.emailFrom.trim(),
        emailTo: form.emailTo.trim(),
        emailTlsMode: form.emailTlsMode || "tls",
        proxyUrl: form.proxyUrl.trim(),
        proxyUsername: form.proxyUsername.trim(),
        proxyPassword: form.proxyPassword,
        defaultTimeoutSec: Number(form.defaultTimeoutSec) || 60,
        defaultMaxRetries: Number(form.defaultMaxRetries) || 3,
        maxConcurrency: Number(form.maxConcurrency) || 4,
      });
      form = { ...updated };
      baseline = JSON.stringify(updated);
      dispatch("saved", updated);
      showMsg("设置已保存");
      return true;
    } catch (err) {
      showMsg(String(err), true);
      return false;
    } finally {
      busy = false;
    }
  }

  async function sendTest(channel: "telegram" | "bark" | "webhook" | "email") {
    testingChannel = channel;
    showMsg("");
    try {
      const ok = await saveAll();
      if (!ok) return;
      await TaskService.testNotification(channel);
      const label =
        channel === "telegram"
          ? "Telegram"
          : channel === "bark"
            ? "Bark"
            : channel === "email"
              ? "邮箱"
              : "Webhook";
      showMsg(`${label} 测试通知已发送`);
    } catch (err) {
      showMsg(String(err), true);
    } finally {
      testingChannel = "";
    }
  }
</script>

<div
  class="backdrop modal-center"
  role="presentation"
  on:click={(e) => e.currentTarget === e.target && dispatch("close")}
>
  <div class="dialog preferences" role="dialog" aria-modal="true" aria-label="设置">
    <aside>
      <h2>设置</h2>
      <nav aria-label="设置分类">
        {#each tabs as item}
          <button
            aria-pressed={tab === item.id}
            on:click={() => {
              tab = item.id;
              if (item.id === "proxy") refreshSystemProxy();
            }}
          >
            <Icons name={item.icon} size={16} />
            {item.label}
          </button>
        {/each}
      </nav>
      <div class="version">
        <span class="num selectable">v{appVersion}</span>
        <button class="text-button" on:click={() => dispatch("checkUpdate")}>
          <Icons name="download" size={14} />
          检查更新
        </button>
      </div>
    </aside>

    <div class="pane-header">
      <h2>{tabs.find((item) => item.id === tab)?.label}</h2>
      <button class="icon-button" title="关闭 (Esc)" aria-label="关闭" on:click={() => dispatch("close")}>
        <Icons name="close" size={16} />
      </button>
    </div>

    {#key tab}
      <div class="pane-body">
        {#if message}
          <div role="status" class="notice selectable {isError ? 'error' : 'success'}">
            <span class="notice-icon"><Icons name={isError ? "x" : "check"} size={14} /></span>
            <div class="notice-body">{message}</div>
          </div>
        {/if}

        {#if tab === "general"}
          <div class="section-block">
            <div class="section-label">外观</div>
            <div class="seg full" role="group" aria-label="界面主题">
              {#each themes as t}
                <button
                  type="button"
                  class:active={form.theme === t.id}
                  aria-pressed={form.theme === t.id}
                  on:click={() => setTheme(t.id)}
                >
                  {t.label}
                </button>
              {/each}
            </div>
          </div>

          <div class="setting-card">
            {#if !webMode}
              <div class="setting-row">
                <div class="setting-row-title">
                  菜单栏图标
                  <div class="setting-row-sub">关闭窗口后在菜单栏后台运行</div>
                </div>
                <button
                  type="button"
                  class="toggle"
                  class:on={form.showInMenuBar}
                  aria-label="菜单栏图标"
                  aria-pressed={form.showInMenuBar}
                  on:click={() => (form.showInMenuBar = !form.showInMenuBar)}
                >
                  <span></span>
                </button>
              </div>
              <div class="setting-row">
                <div>
                  <div class="setting-row-title">登录 macOS 时后台启动</div>
                  <div class="setting-row-sub">静默启动，不打开主窗口</div>
                </div>
                <button
                  type="button"
                  class="toggle"
                  class:on={form.launchAtLogin}
                  aria-label="登录 macOS 时后台启动"
                  aria-pressed={form.launchAtLogin}
                  on:click={() => (form.launchAtLogin = !form.launchAtLogin)}
                >
                  <span></span>
                </button>
              </div>
              <div class="setting-row">
                <div class="setting-row-title">macOS 本地通知</div>
                <button
                  type="button"
                  class="toggle"
                  class:on={form.systemNotify}
                  aria-label="macOS 本地通知"
                  aria-pressed={form.systemNotify}
                  on:click={() => (form.systemNotify = !form.systemNotify)}
                >
                  <span></span>
                </button>
              </div>
            {/if}
            <div class="setting-row">
              <div class="setting-row-title">启动时自动检查更新</div>
              <button
                type="button"
                class="toggle"
                class:on={form.autoCheckUpdates}
                aria-label="启动时自动检查更新"
                aria-pressed={form.autoCheckUpdates}
                on:click={() => (form.autoCheckUpdates = !form.autoCheckUpdates)}
              >
                <span></span>
              </button>
            </div>
          </div>

          <div class="section-block">
            <div class="section-label">脚本运行时</div>
            <div class="field-row">
              <div class="field">
                <label for="def-shell">默认 Shell</label>
                <input id="def-shell" type="text" class="mono" bind:value={form.defaultShell} placeholder={detected.shell || "/bin/zsh"} />
              </div>
              <div class="field">
                <label for="def-python">默认 Python</label>
                <input id="def-python" type="text" class="mono" bind:value={form.defaultPython} placeholder={detected.python || "自动探测 python3"} />
              </div>
            </div>
            <div class="field">
              <label for="extra-path">附加 PATH</label>
              <input id="extra-path" type="text" class="mono" bind:value={form.extraPath} placeholder="/opt/homebrew/bin:/usr/local/bin" />
            </div>
          </div>

          <div class="section-block">
            <div class="section-label">调度限制</div>
            <div class="field-row-3">
              <div class="field">
                <label for="def-timeout">默认超时（秒）</label>
                <input id="def-timeout" type="number" min="1" bind:value={form.defaultTimeoutSec} />
              </div>
              <div class="field">
                <label for="def-retries">默认重试</label>
                <input id="def-retries" type="number" min="1" max="10" bind:value={form.defaultMaxRetries} />
              </div>
              <div class="field">
                <label for="def-conc">最大并发</label>
                <input id="def-conc" type="number" min="1" max="16" bind:value={form.maxConcurrency} />
              </div>
            </div>
          </div>
        {:else if tab === "notify"}
          <div class="section-block">
            <div class="section-head">
              <div class="provider">
                <span class="provider-icon"><Icons name="send" size={14} /></span>
                Telegram
              </div>
              <button
                class="secondary"
                disabled={testingChannel !== "" || busy}
                on:click={() => sendTest("telegram")}
              >
                {testingChannel === "telegram" ? "发送中…" : "发送测试"}
              </button>
            </div>
            <div class="field-row">
              <div class="field">
                <label for="tg-token">Bot Token</label>
                <div class="secret-wrap">
                  {#if showTgToken}
                    <input id="tg-token" type="text" bind:value={form.telegramBotToken} placeholder="123456:ABC-DEF..." />
                  {:else}
                    <input id="tg-token" type="password" bind:value={form.telegramBotToken} placeholder="123456:ABC-DEF..." />
                  {/if}
                  <button
                    type="button"
                    class="secret-eye"
                    aria-label={showTgToken ? "隐藏" : "显示"}
                    on:click={() => (showTgToken = !showTgToken)}
                  >
                    <Icons name={showTgToken ? "eye-off" : "eye"} size={14} />
                  </button>
                </div>
              </div>
              <div class="field">
                <label for="tg-chat">Chat ID</label>
                <input id="tg-chat" type="text" bind:value={form.telegramChatId} placeholder="-100123456789" />
              </div>
            </div>
            <div class="field">
              <label for="tg-tmpl">消息模板</label>
              <textarea id="tg-tmpl" rows="3" bind:value={form.telegramTemplate}></textarea>
              <p class="hint mono">{"{{task}} {{trigger}} {{status}} {{summary}} {{time}} {{urlLine}}"}</p>
            </div>
          </div>

          <div class="section-block">
            <div class="section-head">
              <div class="provider">
                <span class="provider-icon"><Icons name="bell" size={14} /></span>
                Bark
              </div>
              <button
                class="secondary"
                disabled={testingChannel !== "" || busy}
                on:click={() => sendTest("bark")}
              >
                {testingChannel === "bark" ? "发送中…" : "发送测试"}
              </button>
            </div>
            <div class="field-row">
              <div class="field">
                <label for="bark-url">服务器地址</label>
                <input id="bark-url" type="text" bind:value={form.barkServerUrl} placeholder="https://api.day.app" />
              </div>
              <div class="field">
                <label for="bark-key">Bark Key</label>
                <div class="secret-wrap">
                  {#if showBarkKey}
                    <input id="bark-key" type="text" bind:value={form.barkKey} placeholder="设备 Key" />
                  {:else}
                    <input id="bark-key" type="password" bind:value={form.barkKey} placeholder="设备 Key" />
                  {/if}
                  <button
                    type="button"
                    class="secret-eye"
                    aria-label={showBarkKey ? "隐藏" : "显示"}
                    on:click={() => (showBarkKey = !showBarkKey)}
                  >
                    <Icons name={showBarkKey ? "eye-off" : "eye"} size={14} />
                  </button>
                </div>
              </div>
            </div>
            <div class="field-row">
              <div class="field">
                <label for="bark-level">通知级别</label>
                <select id="bark-level" bind:value={form.barkLevel}>
                  <option value="active">默认（active）</option>
                  <option value="timeSensitive">时效性（timeSensitive）</option>
                  <option value="passive">静默（passive）</option>
                </select>
              </div>
              <div class="field">
                <label for="bark-group">分组</label>
                <input id="bark-group" type="text" bind:value={form.barkGroup} placeholder="TaskPod" />
              </div>
            </div>
          </div>

          <div class="section-block">
            <div class="section-head">
              <div class="provider">
                <span class="provider-icon"><Icons name="link" size={14} /></span>
                Webhook
              </div>
              <button
                class="secondary"
                disabled={testingChannel !== "" || busy}
                on:click={() => sendTest("webhook")}
              >
                {testingChannel === "webhook" ? "发送中…" : "发送测试"}
              </button>
            </div>
            <div class="field">
              <label for="wh-url">Endpoint URL</label>
              <input id="wh-url" type="text" class="mono" bind:value={form.webhookUrl} placeholder="https://hooks.example.com/taskpod" />
            </div>
            <div class="field">
              <label for="wh-secret">Secret（可选，写入 X-TaskPod-Secret）</label>
              <div class="secret-wrap">
                {#if showWebhookSecret}
                  <input id="wh-secret" type="text" bind:value={form.webhookSecret} placeholder="可选鉴权密钥" />
                {:else}
                  <input id="wh-secret" type="password" bind:value={form.webhookSecret} placeholder="可选鉴权密钥" />
                {/if}
                <button
                  type="button"
                  class="secret-eye"
                  aria-label={showWebhookSecret ? "隐藏" : "显示"}
                  on:click={() => (showWebhookSecret = !showWebhookSecret)}
                >
                  <Icons name={showWebhookSecret ? "eye-off" : "eye"} size={14} />
                </button>
              </div>
            </div>
            <div class="field">
              <label for="wh-headers">自定义 Headers（每行 Key: Value 或 JSON）</label>
              <textarea id="wh-headers" rows="2" class="mono" bind:value={form.webhookHeaders} placeholder="Authorization: Bearer ..."></textarea>
            </div>
          </div>

          <div class="section-block">
            <div class="section-head">
              <div class="provider">
                <span class="provider-icon"><Icons name="mail" size={14} /></span>
                邮箱（SMTP）
              </div>
              <button
                class="secondary"
                disabled={testingChannel !== "" || busy}
                on:click={() => sendTest("email")}
              >
                {testingChannel === "email" ? "发送中…" : "发送测试"}
              </button>
            </div>
            <div class="field-row-3">
              <div class="field">
                <label for="smtp-host">SMTP 服务器</label>
                <input id="smtp-host" type="text" class="mono" bind:value={form.emailSmtpHost} placeholder="smtp.qq.com" />
              </div>
              <div class="field">
                <label for="smtp-port">端口</label>
                <input id="smtp-port" type="number" min="1" max="65535" bind:value={form.emailSmtpPort} />
              </div>
              <div class="field">
                <label for="smtp-tls">加密方式</label>
                <select
                  id="smtp-tls"
                  bind:value={form.emailTlsMode}
                  on:change={() => {
                    if (form.emailTlsMode === "tls" && (form.emailSmtpPort === 587 || form.emailSmtpPort === 25)) {
                      form.emailSmtpPort = 465;
                    } else if (form.emailTlsMode === "starttls" && (form.emailSmtpPort === 465 || form.emailSmtpPort === 25)) {
                      form.emailSmtpPort = 587;
                    } else if (form.emailTlsMode === "none" && (form.emailSmtpPort === 465 || form.emailSmtpPort === 587)) {
                      form.emailSmtpPort = 25;
                    }
                  }}
                >
                  <option value="tls">SSL / TLS（465）</option>
                  <option value="starttls">STARTTLS（587）</option>
                  <option value="none">无加密（25）</option>
                </select>
              </div>
            </div>
            <div class="field-row">
              <div class="field">
                <label for="smtp-user">账号</label>
                <input id="smtp-user" type="text" bind:value={form.emailUsername} placeholder="you@example.com" />
              </div>
              <div class="field">
                <label for="smtp-pass">密码 / 授权码</label>
                <div class="secret-wrap">
                  {#if showEmailPass}
                    <input id="smtp-pass" type="text" bind:value={form.emailPassword} placeholder="应用专用密码或授权码" />
                  {:else}
                    <input id="smtp-pass" type="password" bind:value={form.emailPassword} placeholder="应用专用密码或授权码" />
                  {/if}
                  <button
                    type="button"
                    class="secret-eye"
                    aria-label={showEmailPass ? "隐藏" : "显示"}
                    on:click={() => (showEmailPass = !showEmailPass)}
                  >
                    <Icons name={showEmailPass ? "eye-off" : "eye"} size={14} />
                  </button>
                </div>
              </div>
            </div>
            <div class="field-row">
              <div class="field">
                <label for="smtp-from">发件人（留空同账号）</label>
                <input id="smtp-from" type="text" bind:value={form.emailFrom} placeholder="可选" />
              </div>
              <div class="field">
                <label for="smtp-to">收件人（多个用逗号分隔）</label>
                <input id="smtp-to" type="text" bind:value={form.emailTo} placeholder="to@example.com" />
              </div>
            </div>
          </div>
        {:else if tab === "proxy"}
          <div class="section-block">
            <div class="section-label">代理模式</div>
            <div class="field">
              <div class="seg full" role="radiogroup" aria-label="代理模式">
                <button
                  type="button"
                  role="radio"
                  aria-checked={form.proxyMode === "system"}
                  class:active={form.proxyMode === "system"}
                  on:click={() => (form.proxyMode = "system")}
                >
                  跟随系统
                </button>
                <button
                  type="button"
                  role="radio"
                  aria-checked={form.proxyMode === "off"}
                  class:active={form.proxyMode === "off"}
                  on:click={() => (form.proxyMode = "off")}
                >
                  直连
                </button>
                <button
                  type="button"
                  role="radio"
                  aria-checked={form.proxyMode === "custom"}
                  class:active={form.proxyMode === "custom"}
                  on:click={() => (form.proxyMode = "custom")}
                >
                  自定义
                </button>
              </div>
            </div>

            {#if form.proxyMode === "system"}
              <div class="proxy-detected">
                <div class="proxy-detected-head">
                  <span class="proxy-detected-title">
                    当前生效代理
                    {#if systemProxy}
                      <span class="pill-badge {systemProxy.enabled ? 'accent' : 'neutral'}">
                        {systemProxy.source === "env"
                          ? "环境变量"
                          : systemProxy.enabled
                            ? "系统代理"
                            : "直连"}
                      </span>
                    {/if}
                  </span>
                  <button
                    type="button"
                    class="icon-button"
                    title="重新检测系统代理"
                    aria-label="重新检测系统代理"
                    disabled={loadingProxy}
                    on:click={refreshSystemProxy}
                  >
                    <Icons name="refresh" size={14} />
                  </button>
                </div>

                {#if loadingProxy && !systemProxy}
                  <div class="proxy-empty">正在检测系统代理…</div>
                {:else if systemProxy?.enabled}
                  <div class="proxy-rows">
                    {#if systemProxy.httpProxy}
                      <div class="proxy-row">
                        <span class="proxy-proto">HTTP</span>
                        <span class="mono selectable">{systemProxy.httpProxy}</span>
                      </div>
                    {/if}
                    {#if systemProxy.httpsProxy}
                      <div class="proxy-row">
                        <span class="proxy-proto">HTTPS</span>
                        <span class="mono selectable">{systemProxy.httpsProxy}</span>
                      </div>
                    {/if}
                    {#if systemProxy.socksProxy}
                      <div class="proxy-row">
                        <span class="proxy-proto">SOCKS5</span>
                        <span class="mono selectable">{systemProxy.socksProxy}</span>
                      </div>
                    {/if}
                    {#if systemProxy.pacUrl}
                      <div class="proxy-row">
                        <span class="proxy-proto">PAC</span>
                        <span class="mono selectable">{systemProxy.pacUrl}</span>
                      </div>
                    {/if}
                  </div>
                {:else}
                  <div class="proxy-empty">未检测到系统代理，当前直连网络</div>
                {/if}
              </div>
            {:else if form.proxyMode === "custom"}
              <div class="field">
                <label for="proxy-url">代理地址</label>
                <input
                  id="proxy-url"
                  type="text"
                  class="mono"
                  bind:value={form.proxyUrl}
                  placeholder="http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
                />
              </div>
              <div class="field-row">
                <div class="field">
                  <label for="proxy-user">用户名</label>
                  <input id="proxy-user" type="text" bind:value={form.proxyUsername} placeholder="可选" />
                </div>
                <div class="field">
                  <label for="proxy-pass">密码</label>
                  <div class="secret-wrap">
                    {#if showProxyPass}
                      <input id="proxy-pass" type="text" bind:value={form.proxyPassword} placeholder="可选" />
                    {:else}
                      <input id="proxy-pass" type="password" bind:value={form.proxyPassword} placeholder="可选" />
                    {/if}
                    <button
                      type="button"
                      class="secret-eye"
                      aria-label={showProxyPass ? "隐藏" : "显示"}
                      on:click={() => (showProxyPass = !showProxyPass)}
                    >
                      <Icons name={showProxyPass ? "eye-off" : "eye"} size={14} />
                    </button>
                  </div>
                </div>
              </div>
            {/if}
          </div>
        {/if}
      </div>
    {/key}

    <div class="pane-footer">
      <span class="hint" role="status">{isDirty ? "有未保存的更改" : ""}</span>
      <div class="footer-group">
        <button class="secondary" on:click={() => dispatch("close")}>关闭</button>
        <button class="primary" disabled={busy || !isDirty} on:click={saveAll}>
          {busy ? "保存中…" : "保存"}
        </button>
      </div>
    </div>
  </div>
</div>

<style>
  .preferences {
    width: min(700px, 100%);
    height: 560px;
    display: grid;
    grid-template-columns: 148px minmax(0, 1fr);
    grid-template-rows: auto minmax(0, 1fr) auto;
  }

  aside {
    grid-row: 1 / -1;
    display: flex;
    flex-direction: column;
    padding: 0 10px 12px;
    border-right: 1px solid var(--line);
    background: var(--card-2);
  }

  aside h2 {
    margin: 0;
    padding: 16px 8px;
    font-size: 14.5px;
    font-weight: 600;
  }

  nav button,
  .provider {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 500;
  }

  nav button {
    height: 32px;
    width: 100%;
    border-radius: 7px;
    padding: 0 8px;
    margin-bottom: 2px;
    color: var(--ctl-fg);
    font-size: 12.5px;
  }

  nav button:hover {
    background: var(--pill);
    color: var(--fg);
  }

  nav button[aria-pressed="true"] {
    background: var(--sel);
    color: var(--fg);
  }

  .version {
    margin-top: auto;
    display: grid;
    justify-items: start;
    gap: 4px;
    color: var(--muted);
    font-size: 11.5px;
  }

  .version span {
    padding-left: 8px;
  }

  .proxy-detected {
    margin-top: 12px;
    padding: 10px 12px;
    border-radius: 10px;
    border: 1px solid var(--line);
    background: var(--card-2);
  }

  .proxy-detected-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 8px;
  }

  .proxy-detected-title {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    font-weight: 500;
    color: var(--fg-2);
  }

  .proxy-rows {
    display: grid;
    gap: 6px;
  }

  .proxy-row {
    display: grid;
    grid-template-columns: 58px minmax(0, 1fr);
    align-items: center;
    gap: 8px;
    font-size: 12px;
    color: var(--fg);
  }

  .proxy-proto {
    font-size: 11px;
    font-weight: 600;
    color: var(--muted);
    letter-spacing: 0.02em;
  }

  .proxy-empty {
    font-size: 12px;
    color: var(--muted);
  }
</style>
