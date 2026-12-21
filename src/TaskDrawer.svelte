<script lang="ts">
  import { createEventDispatcher, onMount } from "svelte";
  import Icons from "./Icons.svelte";
  import {
    TaskService,
    type AppSettings,
    type DeliveryRecord,
    type EnvVar,
    type RunRecord,
    type Task,
    type TestTaskResult,
  } from "./mygo";

  export let task: Task;
  export let settings: AppSettings | null = null;

  const dispatch = createEventDispatcher<{
    close: void;
    updated: string;
    requestDelete: Task;
    openSettings: "notify" | "proxy" | "general";
  }>();

  const webMode = typeof window !== "undefined" && window.__TASKPOD_WEB__ === true;

  const INTERVAL_PRESETS = [
    { label: "30秒", seconds: 30 },
    { label: "1分钟", seconds: 60 },
    { label: "5分钟", seconds: 300 },
    { label: "15分钟", seconds: 900 },
    { label: "1小时", seconds: 3600 },
  ];

  const CRON_PRESETS = [
    { label: "每 5 分钟", expr: "*/5 * * * *" },
    { label: "每小时", expr: "0 * * * *" },
    { label: "每天 09:00", expr: "0 9 * * *" },
    { label: "工作日 09:00", expr: "0 9 * * 1-5" },
    { label: "每周一 09:00", expr: "0 9 * * 1" },
  ];

  const NOTIFY_EVENT_OPTIONS = [
    { id: "failure", label: "执行失败 / 超时" },
    { id: "success", label: "执行成功" },
    { id: "matched", label: "条件命中（协议）" },
    { id: "output_change", label: "输出变化" },
  ] as const;

  let tab: "config" | "script" | "runs" | "deliveries" = "config";
  let saving = false;
  let testing = false;
  let resettingState = false;
  let testResult: TestTaskResult | null = null;
  let feedback = "";
  let feedbackIsError = false;

  // Script editor state
  let scriptText = "";
  let scriptBaseline = "";
  let loadingScript = false;
  let savingScript = false;
  let scriptError = "";

  // History
  let runs: RunRecord[] = [];
  let deliveries: DeliveryRecord[] = [];
  let loadingHistory = false;
  let openLogIds: Record<string, boolean> = {};
  let runLogs: Record<string, string> = {};
  let loadingLogId = "";
  let openPayloadIds: Record<string, boolean> = {};

  // Form fields
  let loadedId = "";
  let lastHistoryKey = "";
  let name = "";
  let description = "";
  let runtime = "shell";
  let interpreter = "";
  let argsText = "";
  let envVars: EnvVar[] = [];
  let workingDir = "";
  let outputMode = "auto";
  let kind = "interval";
  let everySeconds = 300;
  let cronExpr = "0 9 * * *";
  let cronPreviews: string[] = [];
  let cronError = "";
  let startAtLocal = "";
  let onMatch = "stop";
  let onError = "continue";
  let errorThreshold = 3;
  let timeoutSecond = 60;
  let notifyTelegram = false;
  let notifyBark = false;
  let notifyWebhook = false;
  let notifyEmail = false;
  let notifyEvents: string[] = ["failure"];
  let notifyPolicy = "first_match";
  let notifyCooldownSeconds = 0;
  let configJson = "{}";

  let cronTimer: ReturnType<typeof setTimeout> | null = null;

  $: if (task && task.id !== loadedId) {
    loadedId = task.id;
    syncFormFromTask(task);
    testResult = null;
    feedback = "";
    openLogIds = {};
    runLogs = {};
    openPayloadIds = {};
    lastHistoryKey = `${task.id}:${task.runCount}:${task.lastRunAt}:${task.isRunning}`;
    loadHistory();
    if (task.runtime !== "binary") {
      loadScript();
    } else {
      scriptText = "";
      scriptBaseline = "";
      scriptError = "";
      if (tab === "script") tab = "config";
    }
  }

  $: if (task && task.id === loadedId) {
    const key = `${task.id}:${task.runCount}:${task.lastRunAt}:${task.isRunning}`;
    if (key !== lastHistoryKey) {
      lastHistoryKey = key;
      loadHistory(true);
    }
  }

  $: if (kind === "cron") {
    scheduleCronPreview(cronExpr);
  } else {
    cronPreviews = [];
    cronError = "";
  }

  $: configError = validateJson(configJson);
  $: scriptDirty = scriptText !== scriptBaseline;

  $: isDirty = Boolean(
    task &&
      (name !== task.name ||
        description !== (task.description || "") ||
        runtime !== (task.runtime || "shell") ||
        interpreter !== (task.interpreter || "") ||
        argsText.trim() !== formatArgsLine(task.args || []).trim() ||
        JSON.stringify(envVars) !== JSON.stringify(task.env || []) ||
        workingDir !== (task.workingDir || "") ||
        outputMode !== (task.outputMode || "auto") ||
        kind !== (task.schedule.kind || "interval") ||
        Number(everySeconds) !== (task.schedule.everySeconds || 300) ||
        (kind === "cron" && cronExpr.trim() !== (task.schedule.cronExpr || "").trim()) ||
        (kind === "once" && startAtLocal !== toLocalDatetimeInput(task.schedule.startAt)) ||
        onMatch !== (task.onMatch || "stop") ||
        onError !== (task.onError || "continue") ||
        Number(errorThreshold) !== (task.errorThreshold || 3) ||
        Number(timeoutSecond) !== (task.timeoutSecond || 60) ||
        notifyTelegram !== (task.notifyChannels || []).includes("telegram") ||
        notifyBark !== (task.notifyChannels || []).includes("bark") ||
        notifyWebhook !== (task.notifyChannels || []).includes("webhook") ||
        notifyEmail !== (task.notifyChannels || []).includes("email") ||
        JSON.stringify([...notifyEvents].sort()) !== JSON.stringify([...(task.notifyEvents || [])].sort()) ||
        notifyPolicy !== (task.notifyPolicy || "first_match") ||
        Number(notifyCooldownSeconds) !== (task.notifyCooldownSeconds || 0) ||
        configJson.trim() !== (task.configJson || "{}").trim()),
  );

  $: unconfiguredChannels = [
    ...(notifyTelegram && settings && (!settings.telegramBotToken || !settings.telegramChatId)
      ? ["Telegram"]
      : []),
    ...(notifyBark && settings && !settings.barkKey ? ["Bark"] : []),
    ...(notifyWebhook && settings && !settings.webhookUrl ? ["Webhook"] : []),
    ...(notifyEmail && settings && (!settings.emailSmtpHost || !settings.emailTo) ? ["邮箱"] : []),
  ];

  $: hasPersistedState = Boolean(
    (task.lastStateJson && task.lastStateJson !== "{}") ||
      task.lastNotifiedAt ||
      task.lastFingerprint ||
      task.lastOutputHash,
  );

  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        if (tab === "script" && scriptDirty && !savingScript) {
          saveScript();
        } else if (tab === "config" && !saving && isDirty && !configError && !cronError) {
          save();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      if (cronTimer) clearTimeout(cronTimer);
    };
  });

  function formatArgsLine(args: string[]): string {
    return args
      .map((a) => (/[\s"']/.test(a) ? JSON.stringify(a) : a))
      .join(" ");
  }

  function parseArgsLine(raw: string): string[] {
    const matches = raw.match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g);
    if (!matches) return [];
    return matches.map((s) => s.replace(/^["']|["']$/g, ""));
  }

  function syncFormFromTask(t: Task) {
    name = t.name;
    description = t.description || "";
    runtime = t.runtime || "shell";
    interpreter = t.interpreter || "";
    argsText = formatArgsLine(t.args || []);
    envVars = (t.env || []).map((v) => ({ ...v }));
    workingDir = t.workingDir || "";
    outputMode = t.outputMode || "auto";
    kind = t.schedule.kind || "interval";
    everySeconds = t.schedule.everySeconds || 300;
    cronExpr = t.schedule.cronExpr || "0 9 * * *";
    startAtLocal = toLocalDatetimeInput(t.schedule.startAt);
    onMatch = t.onMatch || "stop";
    onError = t.onError || "continue";
    errorThreshold = t.errorThreshold || 3;
    timeoutSecond = t.timeoutSecond || 60;
    notifyTelegram = (t.notifyChannels || []).includes("telegram");
    notifyBark = (t.notifyChannels || []).includes("bark");
    notifyWebhook = (t.notifyChannels || []).includes("webhook");
    notifyEmail = (t.notifyChannels || []).includes("email");
    notifyEvents = [...(t.notifyEvents || [])];
    notifyPolicy = t.notifyPolicy || "first_match";
    notifyCooldownSeconds = t.notifyCooldownSeconds || 0;
    configJson = t.configJson || "{}";
  }

  function scheduleCronPreview(expr: string) {
    if (cronTimer) clearTimeout(cronTimer);
    const trimmed = expr.trim();
    if (!trimmed) {
      cronPreviews = [];
      cronError = "请输入 Cron 表达式";
      return;
    }
    cronTimer = setTimeout(async () => {
      try {
        cronPreviews = await TaskService.previewCron(trimmed, 3);
        cronError = "";
      } catch (err) {
        cronPreviews = [];
        cronError = String(err);
      }
    }, 180);
  }

  function toggleNotifyEvent(ev: string) {
    if (notifyEvents.includes(ev)) {
      notifyEvents = notifyEvents.filter((x) => x !== ev);
    } else {
      notifyEvents = [...notifyEvents, ev];
    }
  }

  function addEnvRow() {
    envVars = [...envVars, { key: "", value: "", secret: false }];
  }

  function removeEnvRow(index: number) {
    envVars = envVars.filter((_, i) => i !== index);
  }

  function validateJson(raw: string): string {
    const trimmed = raw.trim();
    if (!trimmed) return "";
    try {
      JSON.parse(trimmed);
      return "";
    } catch (err) {
      return err instanceof Error ? err.message : "JSON 格式无效";
    }
  }

  function formatConfigJson() {
    const trimmed = configJson.trim() || "{}";
    try {
      configJson = JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
      // Keep invalid text for user correction.
    }
  }

  function toLocalDatetimeInput(rfc3339: string): string {
    if (!rfc3339) return "";
    const d = new Date(rfc3339);
    if (Number.isNaN(d.getTime())) return "";
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
  }

  function fromLocalDatetimeInput(local: string): string {
    if (!local) return "";
    const d = new Date(local);
    if (Number.isNaN(d.getTime())) return "";
    return d.toISOString();
  }

  function setNote(text: string, isError = false) {
    feedback = text;
    feedbackIsError = isError;
  }

  async function loadScript() {
    loadingScript = true;
    scriptError = "";
    try {
      const content = await TaskService.getTaskScript(task.id);
      scriptText = content;
      scriptBaseline = content;
    } catch (err) {
      scriptError = String(err);
    } finally {
      loadingScript = false;
    }
  }

  async function saveScript() {
    savingScript = true;
    feedback = "";
    try {
      await TaskService.saveTaskScript(task.id, scriptText);
      scriptBaseline = scriptText;
      setNote("脚本已保存");
    } catch (err) {
      setNote(String(err), true);
    } finally {
      savingScript = false;
    }
  }

  async function loadHistory(silent = false) {
    if (!silent) loadingHistory = true;
    try {
      const [r, d] = await Promise.all([
        TaskService.listRuns(task.id, 30),
        TaskService.listDeliveries(task.id, 30),
      ]);
      runs = r;
      deliveries = d;
    } catch (err) {
      if (!silent) setNote(String(err), true);
    } finally {
      if (!silent) loadingHistory = false;
    }
  }

  async function save() {
    if (configError || cronError) return;
    saving = true;
    feedback = "";
    try {
      const channels: string[] = [];
      if (notifyTelegram) channels.push("telegram");
      if (notifyBark) channels.push("bark");
      if (notifyWebhook) channels.push("webhook");
      if (notifyEmail) channels.push("email");
      const updated = await TaskService.updateTaskSettings(task.id, {
        name: name.trim(),
        description: description.trim(),
        runtime,
        interpreter: interpreter.trim(),
        args: parseArgsLine(argsText),
        env: envVars.filter((v) => v.key.trim() !== ""),
        workingDir: workingDir.trim(),
        outputMode,
        kind,
        everySeconds: Number(everySeconds) || 300,
        cronExpr: kind === "cron" ? cronExpr.trim() : "",
        startAt: kind === "once" ? fromLocalDatetimeInput(startAtLocal) : "",
        onMatch,
        onError,
        errorThreshold: Number(errorThreshold) || 3,
        timeoutSecond: Number(timeoutSecond) || 60,
        notifyChannels: channels,
        notifyEvents,
        notifyPolicy,
        notifyCooldownSeconds: Number(notifyCooldownSeconds) || 0,
        configJson: configJson.trim() || "{}",
      });
      syncFormFromTask(updated);
      dispatch("updated", "任务配置已保存");
      setNote("配置已保存");
    } catch (err) {
      setNote(String(err), true);
    } finally {
      saving = false;
    }
  }

  async function testScript() {
    testing = true;
    feedback = "";
    try {
      if (tab === "script" && scriptDirty) {
        await TaskService.saveTaskScript(task.id, scriptText);
        scriptBaseline = scriptText;
      }
      testResult = await TaskService.testTask(task.id, configJson);
    } catch (err) {
      setNote(String(err), true);
    } finally {
      testing = false;
    }
  }

  async function runNow() {
    feedback = "";
    try {
      if (tab === "script" && scriptDirty) {
        await TaskService.saveTaskScript(task.id, scriptText);
        scriptBaseline = scriptText;
      }
      await TaskService.runTaskNow(task.id);
      dispatch("updated", "已开始运行");
      setTimeout(() => loadHistory(true), 700);
    } catch (err) {
      setNote(String(err), true);
    }
  }

  async function resetState() {
    resettingState = true;
    feedback = "";
    try {
      await TaskService.resetTaskState(task.id);
      dispatch("updated", "已重置运行状态与通知去重记录");
      setNote("运行状态已重置");
    } catch (err) {
      setNote(String(err), true);
    } finally {
      resettingState = false;
    }
  }

  async function openFolder() {
    try {
      await TaskService.openTaskFolder(task.id);
    } catch (err) {
      setNote(String(err), true);
    }
  }

  async function exportPkg() {
    try {
      const res = await TaskService.exportTask(task.id);
      const bin = atob(res.contentBase64);
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      const blob = new Blob([bytes], { type: "application/zip" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = res.fileName;
      a.click();
      URL.revokeObjectURL(url);
      setNote(`已导出 ${res.fileName}`);
    } catch (err) {
      setNote(String(err), true);
    }
  }

  async function archiveOrRestore() {
    try {
      if (task.status === "archived") {
        await TaskService.restoreTask(task.id);
        dispatch("updated", "已恢复任务");
      } else {
        await TaskService.archiveTask(task.id);
        dispatch("updated", "已归档任务");
      }
      dispatch("close");
    } catch (err) {
      setNote(String(err), true);
    }
  }

  async function retryDelivery(id: string) {
    try {
      await TaskService.retryDelivery(id);
      setNote("已重新触发通知投递");
      setTimeout(() => loadHistory(true), 600);
    } catch (err) {
      setNote(String(err), true);
    }
  }

  async function toggleFullLog(runId: string) {
    if (openLogIds[runId]) {
      openLogIds = { ...openLogIds, [runId]: false };
      return;
    }
    openLogIds = { ...openLogIds, [runId]: true };
    if (runLogs[runId] !== undefined) return;
    loadingLogId = runId;
    try {
      const content = await TaskService.getRunLog(runId);
      runLogs = { ...runLogs, [runId]: content };
    } catch (err) {
      runLogs = { ...runLogs, [runId]: `读取日志失败: ${err}` };
    } finally {
      if (loadingLogId === runId) loadingLogId = "";
    }
  }

  function formatPayload(raw: string) {
    try {
      return JSON.stringify(JSON.parse(raw), null, 2);
    } catch {
      return raw;
    }
  }

  function formatTime(value: string) {
    if (!value || value.startsWith("0001-")) return "—";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return "—";
    return d.toLocaleString("zh-CN", { hour12: false });
  }

  type BadgeIcon = "check" | "pause" | "x" | "dot";
  function runBadge(status: string): { icon: BadgeIcon; cls: string; label: string } {
    if (status === "matched") return { icon: "check", cls: "matched", label: "已命中" };
    if (status === "success") return { icon: "check", cls: "matched", label: "成功" };
    if (status === "not_matched") return { icon: "pause", cls: "", label: "未命中" };
    return { icon: "x", cls: "error", label: "失败" };
  }

  function deliveryBadge(status: string): { icon: BadgeIcon; cls: string; label: string } {
    if (status === "sent") return { icon: "check", cls: "matched", label: "已发送" };
    if (status === "pending") return { icon: "dot", cls: "running", label: "重试中" };
    return { icon: "x", cls: "error", label: "失败" };
  }

  function channelLabel(ch: string) {
    if (ch === "telegram") return "Telegram";
    if (ch === "bark") return "Bark";
    if (ch === "webhook") return "Webhook";
    if (ch === "email") return "邮箱";
    return ch;
  }
</script>

<div
  class="backdrop drawer-side"
  role="presentation"
  on:click={(e) => e.currentTarget === e.target && dispatch("close")}
>
  <div class="drawer" role="dialog" aria-modal="true" aria-label={task.name}>
    <div class="pane-header">
      <div class="pane-header-title">
        <h2>{task.name}</h2>
        <div class="pane-subtitle mono">
          {task.externalPath ? task.scriptPath : task.fileName} · {task.runtime}
          {#if task.version} · v{task.version}{/if}
        </div>
      </div>
      <button class="icon-button" title="关闭 (Esc)" aria-label="关闭" on:click={() => dispatch("close")}>
        <Icons name="close" size={16} />
      </button>
    </div>

    <div class="subtabs">
      <div class="subtabs-list" role="tablist">
        <button
          role="tab"
          aria-selected={tab === "config"}
          class:active={tab === "config"}
          on:click={() => (tab = "config")}
        >
          配置
        </button>
        {#if task.runtime !== "binary"}
          <button
            role="tab"
            aria-selected={tab === "script"}
            class:active={tab === "script"}
            on:click={() => (tab = "script")}
          >
            脚本{#if scriptDirty}*{/if}
          </button>
        {/if}
        <button
          role="tab"
          aria-selected={tab === "runs"}
          class:active={tab === "runs"}
          on:click={() => {
            tab = "runs";
            loadHistory();
          }}
        >
          运行 <span class="num">({runs.length})</span>
        </button>
        <button
          role="tab"
          aria-selected={tab === "deliveries"}
          class:active={tab === "deliveries"}
          on:click={() => {
            tab = "deliveries";
            loadHistory();
          }}
        >
          通知 <span class="num">({deliveries.length})</span>
        </button>
      </div>
      {#if tab === "runs" || tab === "deliveries"}
        <button
          class="icon-button"
          title="刷新记录"
          aria-label="刷新记录"
          disabled={loadingHistory}
          on:click={() => loadHistory()}
          style="margin-bottom: 4px;"
        >
          <Icons name="refresh" size={14} />
        </button>
      {/if}
    </div>

    <div class="pane-body">
      {#if feedback}
        <div class="notice selectable {feedbackIsError ? 'error' : 'neutral'}">
          <span class="notice-icon"><Icons name={feedbackIsError ? "x" : "check"} size={14} /></span>
          <div class="notice-body">{feedback}</div>
        </div>
      {/if}

      <div class="inline-actions">
        <button class="secondary" disabled={testing || Boolean(configError)} on:click={testScript}>
          <Icons name="flask" size={14} />
          {testing ? "测试中…" : "试运行"}
        </button>
        {#if task.status !== "archived"}
          <button class="secondary" disabled={task.isRunning} on:click={runNow}>
            {#if task.isRunning}
              <svg class="spinner-svg" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle
                  class="spinner-ring"
                  cx="8"
                  cy="8"
                  r="5.5"
                  stroke="currentColor"
                  stroke-width="1.5"
                  stroke-dasharray="22 12"
                  stroke-linecap="round"
                />
              </svg>
              运行中…
            {:else}
              <Icons name="play" size={13} />
              立即运行
            {/if}
          </button>
        {/if}
        {#if !webMode}
          <button class="secondary" on:click={openFolder}>
            <Icons name="folder" size={14} />
            打开目录
          </button>
        {/if}
        {#if !task.externalPath}
          <button class="secondary" on:click={exportPkg}>
            <Icons name="download" size={14} />
            导出
          </button>
        {/if}
      </div>

      {#if testResult}
        <div
          class="notice selectable {testResult.status === 'error'
            ? 'error'
            : testResult.status === 'matched' || testResult.status === 'success'
              ? 'success'
              : 'neutral'}"
        >
          <span class="notice-icon">
            <Icons
              name={testResult.status === "error"
                ? "x"
                : testResult.status === "matched" || testResult.status === "success"
                  ? "check"
                  : "pause"}
              size={14}
            />
          </span>
          <div class="notice-body">
            <strong>
              {testResult.status === "matched"
                ? "已命中"
                : testResult.status === "success"
                  ? "执行成功"
                  : testResult.status === "not_matched"
                    ? "未命中"
                    : "执行失败"}
              <span class="num">（退出码 {testResult.exitCode} · {testResult.durationMs}ms）</span>
            </strong>
            {#if testResult.summary}<div>{testResult.summary}</div>{/if}
            {#if testResult.error}<div>{testResult.error}</div>{/if}
            {#if testResult.stderrExcerpt}
              <div class="code-box selectable">stderr: {testResult.stderrExcerpt}</div>
            {/if}
            {#if testResult.stdoutExcerpt}
              <div class="code-box selectable">stdout: {testResult.stdoutExcerpt}</div>
            {/if}
          </div>
        </div>
      {/if}

      {#if tab === "config"}
        {#if task.lastError}
          <div class="notice error selectable">
            <span class="notice-icon"><Icons name="x" size={14} /></span>
            <div class="notice-body">最近错误：{task.lastError}</div>
          </div>
        {/if}

        <div class="section-block">
          <div class="section-label">基本信息</div>
          <div class="field-row">
            <div class="field">
              <label for="t-name">名称</label>
              <input id="t-name" type="text" bind:value={name} />
            </div>
            <div class="field">
              <label for="t-desc">备注</label>
              <input id="t-desc" type="text" bind:value={description} placeholder="可选" />
            </div>
          </div>
          {#if task.readme}
            <div class="field">
              <span class="field-label">README</span>
              <div class="code-box selectable">{task.readme}</div>
            </div>
          {/if}
        </div>

        <div class="section-block">
          <div class="section-label">运行时与参数</div>
          <div class="field-row">
            <div class="field">
              <label for="t-rt">类型</label>
              <select id="t-rt" bind:value={runtime}>
                <option value="shell">Shell</option>
                <option value="python">Python</option>
                <option value="binary">二进制</option>
              </select>
            </div>
            <div class="field">
              <label for="t-mode">输出解析</label>
              <select id="t-mode" bind:value={outputMode}>
                <option value="auto">自动识别（普通 + JSON 协议）</option>
                <option value="plain">普通脚本（按退出码）</option>
                <option value="protocol">严格 JSON 协议</option>
              </select>
            </div>
          </div>

          {#if runtime !== "binary"}
            <div class="field">
              <label for="t-interp">自定义解释器（留空自动选择）</label>
              <input
                id="t-interp"
                type="text"
                class="mono"
                bind:value={interpreter}
                placeholder={runtime === "python" ? "例如 uv run 或 /path/to/.venv/bin/python" : "例如 /bin/bash"}
              />
            </div>
          {/if}

          <div class="field-row">
            <div class="field">
              <label for="t-args">命令行参数</label>
              <input id="t-args" type="text" class="mono" bind:value={argsText} placeholder='例如 --env prod "hello world"' />
            </div>
            <div class="field">
              <label for="t-cwd">工作目录（可选）</label>
              <input id="t-cwd" type="text" class="mono" bind:value={workingDir} placeholder="默认任务目录" />
            </div>
          </div>

          <div class="field">
            <div class="section-head" style="margin-bottom: 6px;">
              <span class="field-label" style="margin: 0;">环境变量</span>
              <button type="button" class="text-button" on:click={addEnvRow}>+ 添加</button>
            </div>
            {#if envVars.length > 0}
              <div class="env-list">
                {#each envVars as row, idx}
                  <div class="env-row">
                    <input type="text" class="mono" bind:value={row.key} placeholder="KEY" />
                    {#if row.secret}
                      <input type="password" class="mono" bind:value={row.value} placeholder="VALUE" />
                    {:else}
                      <input type="text" class="mono" bind:value={row.value} placeholder="VALUE" />
                    {/if}
                    <label class="env-secret-toggle">
                      <input type="checkbox" bind:checked={row.secret} />
                      脱敏
                    </label>
                    <button type="button" class="icon-button" aria-label="删除变量" on:click={() => removeEnvRow(idx)}>
                      <Icons name="close" size={13} />
                    </button>
                  </div>
                {/each}
              </div>
            {/if}
          </div>
        </div>

        <div class="section-block">
          <div class="section-label">定时计划</div>
          <div class="field">
            <div class="seg full" role="radiogroup" aria-label="调度方式">
              <button type="button" role="radio" aria-checked={kind === "cron"} class:active={kind === "cron"} on:click={() => (kind = "cron")}>
                Cron
              </button>
              <button type="button" role="radio" aria-checked={kind === "interval"} class:active={kind === "interval"} on:click={() => (kind = "interval")}>
                固定间隔
              </button>
              <button type="button" role="radio" aria-checked={kind === "once"} class:active={kind === "once"} on:click={() => (kind = "once")}>
                单次
              </button>
              <button type="button" role="radio" aria-checked={kind === "manual"} class:active={kind === "manual"} on:click={() => (kind = "manual")}>
                仅手动
              </button>
            </div>
          </div>

          {#if kind === "cron"}
            <div class="field">
              <label for="sched-cron">Cron 表达式（分 时 日 月 周）</label>
              <input id="sched-cron" type="text" class="mono" bind:value={cronExpr} placeholder="0 9 * * *" />
              <div class="preset-row">
                {#each CRON_PRESETS as p}
                  <button
                    type="button"
                    class="preset-chip"
                    class:active={cronExpr.trim() === p.expr}
                    on:click={() => (cronExpr = p.expr)}
                  >
                    {p.label}
                  </button>
                {/each}
              </div>
              {#if cronError}
                <p class="hint err-text">{cronError}</p>
              {:else if cronPreviews.length > 0}
                <div class="cron-preview">
                  <span>下次运行：</span>
                  {#each cronPreviews as ts}
                    <span class="cron-preview-pill">{ts}</span>
                  {/each}
                </div>
              {/if}
            </div>
          {:else if kind === "interval"}
            <div class="field">
              <label for="schedule-interval">循环间隔（秒）</label>
              <input id="schedule-interval" type="number" min="1" bind:value={everySeconds} />
              <div class="preset-row">
                {#each INTERVAL_PRESETS as preset}
                  <button
                    type="button"
                    class="preset-chip num"
                    class:active={Number(everySeconds) === preset.seconds}
                    on:click={() => (everySeconds = preset.seconds)}
                  >
                    {preset.label}
                  </button>
                {/each}
              </div>
            </div>
          {:else if kind === "once"}
            <div class="field">
              <label for="schedule-start">执行时间（留空则启动后立即执行）</label>
              <input id="schedule-start" type="datetime-local" bind:value={startAtLocal} />
            </div>
          {/if}

          <div class={onError === "pause" ? "field-row-3" : "field-row"}>
            <div class="field">
              <label for="timeout-sec">超时（秒）</label>
              <input id="timeout-sec" type="number" min="1" bind:value={timeoutSecond} />
            </div>
            <div class="field">
              <label for="on-error">失败策略</label>
              <select id="on-error" bind:value={onError}>
                <option value="continue">继续下次调度</option>
                <option value="retry">立即重试</option>
                <option value="pause">连续失败后暂停</option>
              </select>
            </div>
            {#if onError === "pause"}
              <div class="field">
                <label for="err-th">暂停阈值</label>
                <input id="err-th" type="number" min="1" bind:value={errorThreshold} />
              </div>
            {/if}
          </div>
        </div>

        <div class="section-block">
          <div class="section-label">事件通知</div>
          <div class="field">
            <span class="field-label">触发条件</span>
            <div class="trigger-grid">
              {#each NOTIFY_EVENT_OPTIONS as opt}
                <label class="trigger-chip" class:checked={notifyEvents.includes(opt.id)}>
                  <input
                    type="checkbox"
                    checked={notifyEvents.includes(opt.id)}
                    on:change={() => toggleNotifyEvent(opt.id)}
                  />
                  <span>{opt.label}</span>
                </label>
              {/each}
            </div>
          </div>

          <div class="field">
            <span class="field-label">推送渠道</span>
            <div class="check-group">
              <label class="check-row"><input type="checkbox" bind:checked={notifyTelegram} /> Telegram</label>
              <label class="check-row"><input type="checkbox" bind:checked={notifyBark} /> Bark</label>
              <label class="check-row"><input type="checkbox" bind:checked={notifyWebhook} /> Webhook</label>
              <label class="check-row"><input type="checkbox" bind:checked={notifyEmail} /> 邮箱</label>
            </div>
          </div>

          {#if unconfiguredChannels.length > 0}
            <div class="notice warning">
              <span class="notice-icon"><Icons name="alert" size={14} /></span>
              <div class="notice-body">
                {unconfiguredChannels.join("、")} 尚未完成配置
              </div>
              <button
                type="button"
                class="text-button notice-action"
                on:click={() => dispatch("openSettings", "notify")}
              >
                去配置
              </button>
            </div>
          {/if}

          <div class={notifyEvents.includes("matched") || outputMode === "protocol" ? "field-row-3" : "field-row"}>
            <div class="field">
              <label for="cooldown">通知冷却（秒）</label>
              <input id="cooldown" type="number" min="0" bind:value={notifyCooldownSeconds} />
            </div>
            {#if notifyEvents.includes("matched") || outputMode === "protocol"}
              <div class="field">
                <label for="notify-policy">命中去重</label>
                <select id="notify-policy" bind:value={notifyPolicy}>
                  <option value="first_match">首次命中通知</option>
                  <option value="on_change">内容变化通知</option>
                  <option value="every_match">每次命中都通知</option>
                </select>
              </div>
              <div class="field">
                <label for="on-match">命中后</label>
                <select id="on-match" bind:value={onMatch}>
                  <option value="stop">停止调度</option>
                  <option value="continue">继续调度</option>
                </select>
              </div>
            {/if}
          </div>
        </div>

        {#if outputMode !== "plain"}
          <div class="section-block">
            <div class="section-head">
              <span class="section-label" style="margin: 0;">协议 JSON 参数（stdin.config）</span>
              <button type="button" class="text-button" on:click={formatConfigJson}>格式化</button>
            </div>
            <div class="field">
              <textarea class="mono" rows="4" spellcheck="false" bind:value={configJson}></textarea>
              {#if configError}<p class="hint err-text">{configError}</p>{/if}
            </div>
          </div>
        {/if}

        <div class="section-block">
          <div class="section-label">维护</div>
          <div class="inline-actions" style="margin-bottom: 0;">
            {#if hasPersistedState}
              <button type="button" class="secondary" disabled={resettingState} on:click={resetState}>
                <Icons name="rotate-ccw" size={13} />
                {resettingState ? "重置中…" : "重置状态与去重"}
              </button>
            {/if}
            <button type="button" class="secondary" on:click={archiveOrRestore}>
              <Icons name="archive" size={13} />
              {task.status === "archived" ? "恢复任务" : "归档任务"}
            </button>
            {#if task.status === "archived"}
              <button type="button" class="danger-button" on:click={() => dispatch("requestDelete", task)}>
                <Icons name="trash" size={13} />
                永久删除
              </button>
            {/if}
          </div>
        </div>
      {:else if tab === "script"}
        {#if loadingScript}
          <p class="hint">正在加载脚本…</p>
        {:else if scriptError}
          <div class="notice error">
            <span class="notice-icon"><Icons name="x" size={14} /></span>
            <div class="notice-body">{scriptError}</div>
          </div>
        {:else}
          <div class="field">
            <textarea
              class="script-editor tall mono"
              spellcheck="false"
              bind:value={scriptText}
            ></textarea>
          </div>
        {/if}
      {:else if tab === "runs"}
        {#if runs.length === 0}
          <p class="hint">暂无运行记录</p>
        {:else}
          <div class="record-list">
            {#each runs as r (r.id)}
              {@const b = runBadge(r.status)}
              <div class="record-item">
                <div class="record-head">
                  <div class="record-title">
                    <span class="status-mark {b.cls}"><Icons name={b.icon} size={12} /></span>
                    <span>{b.label}</span>
                    <span class="record-meta num">退出码 {r.exitCode} · {r.durationMs}ms</span>
                  </div>
                  <span class="record-meta num">{formatTime(r.startedAt)}</span>
                </div>
                {#if r.summary}<div class="selectable" style="font-size: 12.5px;">{r.summary}</div>{/if}
                {#if r.error}<div class="err-text selectable" style="font-size: 12.5px;">{r.error}</div>{/if}
                {#if r.stderrExcerpt && !openLogIds[r.id]}
                  <div class="code-box compact selectable">{r.stderrExcerpt}</div>
                {/if}
                {#if r.logPath}
                  <div style="margin-top: 6px;">
                    <button type="button" class="text-button" on:click={() => toggleFullLog(r.id)}>
                      <Icons name="file-text" size={12} />
                      {openLogIds[r.id] ? "收起完整日志" : "查看完整日志"}
                    </button>
                  </div>
                  {#if openLogIds[r.id]}
                    <div class="code-box selectable">
                      {loadingLogId === r.id ? "加载中…" : runLogs[r.id] || "(空日志)"}
                    </div>
                  {/if}
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      {:else if tab === "deliveries"}
        {#if deliveries.length === 0}
          <p class="hint">暂无通知投递记录</p>
        {:else}
          <div class="record-list">
            {#each deliveries as d (d.id)}
              {@const b = deliveryBadge(d.status)}
              <div class="record-item">
                <div class="record-head">
                  <div class="record-title">
                    <span class="status-mark {b.cls}"><Icons name={b.icon} size={12} /></span>
                    <span>{channelLabel(d.channel)}</span>
                    <span class="record-meta">{b.label} · {d.attempts}/{d.maxAttempts}</span>
                  </div>
                  <div class="record-meta num">{formatTime(d.createdAt)}</div>
                </div>
                {#if d.lastError}<div class="err-text selectable" style="font-size: 12px;">{d.lastError}</div>{/if}
                <div style="margin-top: 6px; display: flex; gap: 10px;">
                  <button
                    type="button"
                    class="text-button"
                    on:click={() => (openPayloadIds = { ...openPayloadIds, [d.id]: !openPayloadIds[d.id] })}
                  >
                    {openPayloadIds[d.id] ? "隐藏载荷" : "查看载荷"}
                  </button>
                  {#if d.status === "failed"}
                    <button type="button" class="text-button" on:click={() => retryDelivery(d.id)}>
                      重试
                    </button>
                  {/if}
                </div>
                {#if openPayloadIds[d.id]}
                  <div class="code-box selectable">{formatPayload(d.payloadJson)}</div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      {/if}
    </div>

    <div class="pane-footer">
      <span class="hint">
        {#if tab === "script" && scriptDirty}
          脚本已修改
        {:else if tab === "config" && isDirty}
          配置已修改
        {/if}
      </span>
      <div class="footer-group">
        <button class="secondary" on:click={() => dispatch("close")}>关闭</button>
        {#if tab === "script"}
          <button class="primary" disabled={savingScript || !scriptDirty} on:click={saveScript}>
            {savingScript ? "保存中…" : "保存脚本"}
          </button>
        {:else if tab === "config"}
          <button class="primary" disabled={saving || !isDirty || Boolean(configError) || Boolean(cronError)} on:click={save}>
            {saving ? "保存中…" : "保存配置"}
          </button>
        {/if}
      </div>
    </div>
  </div>
</div>
