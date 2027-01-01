<script lang="ts">
  import { createEventDispatcher, onMount } from "svelte";
  import Icons from "./Icons.svelte";
  import NumberStepper from "./components/NumberStepper.svelte";
  import SelectMenu from "./components/SelectMenu.svelte";
  import { TaskService, type AppSettings, type RuntimeInfo, type SystemProxyInfo } from "./mygo";
  import { focusTrap, formatError, tooltip } from "./ui";

  export let settings: AppSettings;
  export let initialTab: "notify" | "proxy" | "general" = "general";

  const dispatch = createEventDispatcher<{
    close: void;
    saved: AppSettings;
    previewTheme: string;
    checkUpdate: void;
  }>();

  const tabs = [
    { id: "general", label: "常规", icon: "settings" },
    { id: "notify", label: "通知", icon: "bell" },
    { id: "proxy", label: "代理", icon: "globe" },
  ] as const;

  const notifyProviders = [
    { id: "telegram", label: "Telegram", icon: "send" },
    { id: "bark", label: "Bark", icon: "bell" },
    { id: "webhook", label: "Webhook", icon: "link" },
    { id: "email", label: "邮箱", icon: "mail" },
  ] as const;

  const themes = [
    { id: "system", label: "系统" },
    { id: "light", label: "浅色" },
    { id: "dark", label: "深色" },
  ] as const;

  const templateVars = [
    { token: "{{task}}", label: "任务" },
    { token: "{{trigger}}", label: "触发" },
    { token: "{{status}}", label: "状态" },
    { token: "{{summary}}", label: "摘要" },
    { token: "{{time}}", label: "时间" },
    { token: "{{urlLine}}", label: "链接" },
  ] as const;

  const barkLevelOptions = [
    { value: "active", label: "默认" },
    { value: "timeSensitive", label: "时效性" },
    { value: "passive", label: "静默" },
  ];

  const tlsModeOptions = [
    { value: "tls", label: "SSL / TLS", hint: "465" },
    { value: "starttls", label: "STARTTLS", hint: "587" },
    { value: "none", label: "无加密", hint: "25" },
  ];

  function onTlsModeChange(next: string) {
    if (next === "tls" && (form.emailSmtpPort === 587 || form.emailSmtpPort === 25)) {
      form.emailSmtpPort = 465;
    } else if (next === "starttls" && (form.emailSmtpPort === 465 || form.emailSmtpPort === 25)) {
      form.emailSmtpPort = 587;
    } else if (next === "none" && (form.emailSmtpPort === 465 || form.emailSmtpPort === 587)) {
      form.emailSmtpPort = 25;
    }
  }

  const webMode = typeof window !== "undefined" && window.__TASKPOD_WEB__ === true;

  let tab: "notify" | "proxy" | "general" = initialTab;
  let notifyTab: "telegram" | "bark" | "webhook" | "email" = "telegram";
  let form: AppSettings = { ...settings };
  let baseline = JSON.stringify(settings);
  let appVersion = "";
  let detected: RuntimeInfo = { shell: "/bin/zsh", python: "", uv: "" };
  let systemProxy: SystemProxyInfo | null = null;
  let loadingProxy = false;

  let showTgToken = false;
  let showBarkKey = false;
  let showWebhookSecret = false;
  let showEmailPass = false;
  let showProxyPass = false;

  let confirmDiscard = false;
  let busy = false;
  let testingChannel = "";
  let message = "";
  let isError = false;
  let msgTimer: ReturnType<typeof setTimeout> | null = null;
  let tgTextarea: HTMLTextAreaElement | null = null;

  $: isDirty = JSON.stringify(form) !== baseline;
  $: if (!isDirty) confirmDiscard = false;

  $: providerConfigured = {
    telegram: Boolean(form.telegramBotToken.trim() && form.telegramChatId.trim()),
    bark: Boolean(form.barkKey.trim()),
    webhook: Boolean(form.webhookUrl.trim()),
    email: Boolean(form.emailSmtpHost.trim() && form.emailTo.trim()),
  };

  export function requestClose() {
    if (isDirty && !confirmDiscard) {
      confirmDiscard = true;
      return;
    }
    dispatch("close");
  }

  onMount(() => {
    Promise.all([
      TaskService.getSettings(),
      TaskService.getAppVersion(),
      TaskService.detectRuntimes(),
    ])
      .then(([cfg, ver, rt]) => {
        if (JSON.stringify(form) === baseline) {
          form = { ...cfg };
          baseline = JSON.stringify(cfg);
        }
        appVersion = ver;
        detected = rt;
      })
      .catch(() => {});

    if (tab === "proxy") {
      void refreshSystemProxy();
    }

    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        if (!busy && isDirty) saveAll();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      if (msgTimer) clearTimeout(msgTimer);
    };
  });

  function showMsg(text: string, err = false) {
    message = text;
    isError = err;
    if (msgTimer) clearTimeout(msgTimer);
    if (text && !err) {
      msgTimer = setTimeout(() => {
        message = "";
      }, 3000);
    }
  }

  function setTheme(next: "system" | "light" | "dark") {
    form.theme = next;
    dispatch("previewTheme", next);
  }

  function insertTemplateVar(token: string) {
    if (!tgTextarea) {
      form.telegramTemplate = (form.telegramTemplate || "") + token;
      return;
    }
    const start = tgTextarea.selectionStart ?? form.telegramTemplate.length;
    const end = tgTextarea.selectionEnd ?? start;
    form.telegramTemplate =
      form.telegramTemplate.slice(0, start) + token + form.telegramTemplate.slice(end);
    requestAnimationFrame(() => {
      tgTextarea?.focus();
      tgTextarea?.setSelectionRange(start + token.length, start + token.length);
    });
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
        emailSmtpPort: Math.min(65535, Math.max(1, Number(form.emailSmtpPort) || 465)),
        emailUsername: form.emailUsername.trim(),
        emailPassword: form.emailPassword,
        emailFrom: form.emailFrom.trim(),
        emailTo: form.emailTo.trim(),
        emailTlsMode: form.emailTlsMode || "tls",
        proxyUrl: form.proxyUrl.trim(),
        proxyUsername: form.proxyUsername.trim(),
        proxyPassword: form.proxyPassword,
        defaultTimeoutSec: Math.max(1, Number(form.defaultTimeoutSec) || 60),
        defaultMaxRetries: Math.min(10, Math.max(1, Number(form.defaultMaxRetries) || 3)),
        maxConcurrency: Math.min(16, Math.max(1, Number(form.maxConcurrency) || 4)),
      });
      form = { ...updated };
      baseline = JSON.stringify(updated);
      dispatch("saved", updated);
      showMsg("设置已保存");
      return true;
    } catch (err) {
      showMsg(formatError(err), true);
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
      showMsg(`${label} 测试已发送`);
    } catch (err) {
      showMsg(formatError(err), true);
    } finally {
      testingChannel = "";
    }
  }
</script>

<div
  class="backdrop modal-center"
  role="presentation"
  on:click={(e) => e.currentTarget === e.target && requestClose()}
>
  <div class="dialog preferences" role="dialog" aria-modal="true" aria-label="设置" use:focusTrap>
    <aside>
      <h2>设置</h2>
      <nav aria-label="设置分类">
        {#each tabs as item}
          <button
            aria-current={tab === item.id ? "page" : undefined}
            class:active={tab === item.id}
            on:click={() => {
              tab = item.id;
              message = "";
              if (item.id === "proxy") refreshSystemProxy();
            }}
          >
            <Icons name={item.icon} size={16} />
            {item.label}
          </button>
        {/each}
      </nav>
      <div class="version">
        {#if appVersion}<span class="num selectable">v{appVersion}</span>{/if}
        <button class="text-button" on:click={() => dispatch("checkUpdate")}>
          <Icons name="download" size={14} />
          检查更新
        </button>
      </div>
    </aside>

    <div class="pane-header">
      <h3>{tabs.find((item) => item.id === tab)?.label}</h3>
      <button class="icon-button" use:tooltip={{ text: "关闭", shortcut: "Esc" }} aria-label="关闭" on:click={requestClose}>
        <Icons name="close" size={16} />
      </button>
    </div>

    <div class="pane-body">
      {#if message}
        <div role={isError ? "alert" : "status"} class="notice selectable {isError ? 'error' : 'success'}">
          <span class="notice-icon"><Icons name={isError ? "x" : "check"} size={14} /></span>
          <div class="notice-body">{message}</div>
        </div>
      {/if}

      {#if tab === "general"}
        <div class="section-block">
          <div class="section-label">外观</div>
          <div class="seg full" role="radiogroup" aria-label="界面主题">
            {#each themes as t}
              <button
                type="button"
                role="radio"
                class:active={form.theme === t.id}
                aria-checked={form.theme === t.id}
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
              <div>
                <div class="setting-row-title">菜单栏常驻</div>
                <div class="setting-row-sub">关闭窗口后在菜单栏后台运行</div>
              </div>
              <button
                type="button"
                role="switch"
                class="toggle"
                class:on={form.showInMenuBar}
                aria-label="菜单栏常驻"
                aria-checked={form.showInMenuBar}
                on:click={() => (form.showInMenuBar = !form.showInMenuBar)}
              >
                <span></span>
              </button>
            </div>
            <div class="setting-row">
              <div>
                <div class="setting-row-title">开机后台启动</div>
                <div class="setting-row-sub">登录 macOS 时静默运行，不打开窗口</div>
              </div>
              <button
                type="button"
                role="switch"
                class="toggle"
                class:on={form.launchAtLogin}
                aria-label="开机后台启动"
                aria-checked={form.launchAtLogin}
                on:click={() => (form.launchAtLogin = !form.launchAtLogin)}
              >
                <span></span>
              </button>
            </div>
            <div class="setting-row">
              <div class="setting-row-title">系统本地通知</div>
              <button
                type="button"
                role="switch"
                class="toggle"
                class:on={form.systemNotify}
                aria-label="系统本地通知"
                aria-checked={form.systemNotify}
                on:click={() => (form.systemNotify = !form.systemNotify)}
              >
                <span></span>
              </button>
            </div>
          {/if}
          <div class="setting-row">
            <div class="setting-row-title">启动时检查更新</div>
            <button
              type="button"
              role="switch"
              class="toggle"
              class:on={form.autoCheckUpdates}
              aria-label="启动时检查更新"
              aria-checked={form.autoCheckUpdates}
              on:click={() => (form.autoCheckUpdates = !form.autoCheckUpdates)}
            >
              <span></span>
            </button>
          </div>
        </div>

        <div class="section-block">
          <div class="section-label">运行时</div>
          <div class="field-row">
            <div class="field">
              <label for="def-shell">默认 Shell</label>
              <input id="def-shell" type="text" class="mono" bind:value={form.defaultShell} placeholder={detected.shell || "/bin/zsh"} />
            </div>
            <div class="field">
              <label for="def-python">默认 Python</label>
              <input id="def-python" type="text" class="mono" bind:value={form.defaultPython} placeholder={detected.python || "自动探测"} />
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
              <label for="def-timeout">超时</label>
              <NumberStepper id="def-timeout" bind:value={form.defaultTimeoutSec} min={1} step={10} unit="秒" />
            </div>
            <div class="field">
              <label for="def-retries">失败重试</label>
              <NumberStepper id="def-retries" bind:value={form.defaultMaxRetries} min={1} max={10} unit="次" />
            </div>
            <div class="field">
              <label for="def-conc">最大并发</label>
              <NumberStepper id="def-conc" bind:value={form.maxConcurrency} min={1} max={16} />
            </div>
          </div>
        </div>
      {:else if tab === "notify"}
        <div class="provider-tabs" role="tablist" aria-label="通知渠道">
          {#each notifyProviders as p}
            <button
              type="button"
              role="tab"
              aria-selected={notifyTab === p.id}
              class:active={notifyTab === p.id}
              on:click={() => (notifyTab = p.id)}
            >
              <Icons name={p.icon} size={13} />
              <span>{p.label}</span>
              {#if providerConfigured[p.id]}
                <span class="config-dot" aria-label="已配置"></span>
              {/if}
            </button>
          {/each}
        </div>

        {#if notifyTab === "telegram"}
          <div class="section-block">
            <div class="section-head">
              <span class="section-label">Telegram</span>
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
              <textarea bind:this={tgTextarea} id="tg-tmpl" rows="3" bind:value={form.telegramTemplate}></textarea>
              <div class="preset-row">
                {#each templateVars as v}
                  <button
                    type="button"
                    class="preset-chip"
                    use:tooltip={v.token}
                    on:click={() => insertTemplateVar(v.token)}
                  >
                    + {v.label}
                  </button>
                {/each}
              </div>
            </div>
          </div>
        {:else if notifyTab === "bark"}
          <div class="section-block">
            <div class="section-head">
              <span class="section-label">Bark</span>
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
                <SelectMenu id="bark-level" bind:value={form.barkLevel} options={barkLevelOptions} />
              </div>
              <div class="field">
                <label for="bark-group">分组</label>
                <input id="bark-group" type="text" bind:value={form.barkGroup} placeholder="TaskPod" />
              </div>
            </div>
          </div>
        {:else if notifyTab === "webhook"}
          <div class="section-block">
            <div class="section-head">
              <span class="section-label">Webhook</span>
              <button
                class="secondary"
                disabled={testingChannel !== "" || busy}
                on:click={() => sendTest("webhook")}
              >
                {testingChannel === "webhook" ? "发送中…" : "发送测试"}
              </button>
            </div>
            <div class="field">
              <label for="wh-url">回调地址</label>
              <input id="wh-url" type="text" class="mono" bind:value={form.webhookUrl} placeholder="https://hooks.example.com/taskpod" />
            </div>
            <div class="field">
              <label for="wh-secret">签名密钥</label>
              <div class="secret-wrap">
                {#if showWebhookSecret}
                  <input id="wh-secret" type="text" bind:value={form.webhookSecret} placeholder="写入 X-TaskPod-Secret" />
                {:else}
                  <input id="wh-secret" type="password" bind:value={form.webhookSecret} placeholder="写入 X-TaskPod-Secret" />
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
              <label for="wh-headers">自定义请求头</label>
              <textarea id="wh-headers" rows="3" class="mono" bind:value={form.webhookHeaders} placeholder="Authorization: Bearer ..."></textarea>
            </div>
          </div>
        {:else}
          <div class="section-block">
            <div class="section-head">
              <span class="section-label">邮箱（SMTP）</span>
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
                <NumberStepper id="smtp-port" bind:value={form.emailSmtpPort} min={1} max={65535} />
              </div>
              <div class="field">
                <label for="smtp-tls">加密</label>
                <SelectMenu
                  id="smtp-tls"
                  bind:value={form.emailTlsMode}
                  options={tlsModeOptions}
                  on:change={(e) => onTlsModeChange(e.detail)}
                />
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
                    <input id="smtp-pass" type="text" bind:value={form.emailPassword} />
                  {:else}
                    <input id="smtp-pass" type="password" bind:value={form.emailPassword} />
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
                <label for="smtp-from">发件人</label>
                <input id="smtp-from" type="text" bind:value={form.emailFrom} placeholder="默认同账号" />
              </div>
              <div class="field">
                <label for="smtp-to">收件人</label>
                <input id="smtp-to" type="text" bind:value={form.emailTo} placeholder="a@example.com, b@example.com" />
              </div>
            </div>
          </div>
        {/if}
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
                  当前代理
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
                  use:tooltip={"重新检测"}
                  aria-label="重新检测系统代理"
                  disabled={loadingProxy}
                  on:click={refreshSystemProxy}
                >
                  <Icons name="refresh" size={14} />
                </button>
              </div>

              {#if loadingProxy && !systemProxy}
                <div class="proxy-empty">检测中…</div>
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
                <div class="proxy-empty">未检测到系统代理</div>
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
                placeholder="http://127.0.0.1:7890"
              />
            </div>
            <div class="field-row">
              <div class="field">
                <label for="proxy-user">用户名</label>
                <input id="proxy-user" type="text" bind:value={form.proxyUsername} />
              </div>
              <div class="field">
                <label for="proxy-pass">密码</label>
                <div class="secret-wrap">
                  {#if showProxyPass}
                    <input id="proxy-pass" type="text" bind:value={form.proxyPassword} />
                  {:else}
                    <input id="proxy-pass" type="password" bind:value={form.proxyPassword} />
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

    <div class="pane-footer">
      {#if confirmDiscard}
        <span class="hint err-text">放弃未保存的更改？</span>
        <div class="footer-group">
          <button class="secondary" on:click={() => (confirmDiscard = false)}>继续编辑</button>
          <button class="danger-button" on:click={() => dispatch("close")}>放弃</button>
        </div>
      {:else}
        <span class="hint" role="status">{isDirty ? "未保存" : ""}</span>
        <div class="footer-group">
          <button class="secondary" on:click={requestClose}>关闭</button>
          <button class="primary" disabled={busy || !isDirty} on:click={saveAll}>
            {busy ? "保存中…" : "保存"}
          </button>
        </div>
      {/if}
    </div>
  </div>
</div>

<style>
  .preferences {
    width: min(680px, 100%);
    height: min(540px, calc(100vh - 48px));
    display: grid;
    grid-template-columns: 140px minmax(0, 1fr);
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
    padding: 15px 8px;
    font-size: 14.5px;
    font-weight: 600;
  }

  nav button {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 500;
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

  nav button.active {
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

  .provider-tabs {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 4px;
    padding: 3px;
    border-radius: 9px;
    background: var(--pill);
    margin-bottom: 14px;
  }

  .provider-tabs button {
    height: 28px;
    padding: 0 8px;
    border-radius: 7px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    font-size: 12px;
    font-weight: 500;
    color: var(--ctl-fg);
    white-space: nowrap;
  }

  .provider-tabs button:active {
    transform: none;
  }

  .provider-tabs button:hover:not(.active) {
    color: var(--fg);
  }

  .provider-tabs button.active {
    background: var(--thumb-bg);
    color: var(--fg);
    box-shadow: var(--thumb-shadow);
  }

  .config-dot {
    width: 5px;
    height: 5px;
    border-radius: 999px;
    background: var(--ok);
    flex-shrink: 0;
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
    font-size: 10.5px;
    font-weight: 600;
    letter-spacing: 0.04em;
    color: var(--muted);
  }

  .proxy-empty {
    font-size: 12px;
    color: var(--muted);
  }

  @media (max-width: 640px) {
    .preferences {
      grid-template-columns: 1fr;
      grid-template-rows: auto auto minmax(0, 1fr) auto;
      height: min(620px, calc(100vh - 32px));
    }

    aside {
      grid-row: auto;
      flex-direction: row;
      align-items: center;
      gap: 8px;
      padding: 8px 12px;
      border-right: 0;
      border-bottom: 1px solid var(--line);
    }

    aside h2,
    .version span {
      display: none;
    }

    aside nav {
      display: flex;
      gap: 4px;
      flex: 1;
    }

    nav button {
      width: auto;
      margin-bottom: 0;
    }

    .version {
      margin-top: 0;
    }
  }
</style>
