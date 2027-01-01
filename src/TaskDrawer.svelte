<script lang="ts">
  import { createEventDispatcher, onMount } from "svelte";
  import Icons from "./Icons.svelte";
  import CheckToggle from "./components/CheckToggle.svelte";
  import DateTimeField from "./components/DateTimeField.svelte";
  import NumberStepper from "./components/NumberStepper.svelte";
  import SelectMenu from "./components/SelectMenu.svelte";
  import {
    TaskService,
    events as appEvents,
    type AppSettings,
    type DeliveryRecord,
    type EnvVar,
    type RunRecord,
    type Task,
    type TestTaskResult,
  } from "./mygo";
  import { copyText, focusTrap, formatError, handleEditorTab, tooltip } from "./ui";

  export let task: Task;
  export let initialTab: "config" | "script" | "runs" | "deliveries" = "config";
  export let settings: AppSettings | null = null;

  interface EnvRow extends EnvVar {
    _id: number;
  }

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
  ];

  const NOTIFY_EVENT_OPTIONS = [
    { id: "failure", label: "失败 / 超时" },
    { id: "success", label: "执行成功" },
    { id: "matched", label: "条件命中" },
    { id: "output_change", label: "输出变化" },
  ] as const;

  const ON_ERROR_OPTIONS = [
    { value: "continue", label: "继续调度" },
    { value: "retry", label: "立即重试" },
    { value: "pause", label: "连续失败暂停" },
  ];

  const NOTIFY_POLICY_OPTIONS = [
    { value: "first_match", label: "首次命中" },
    { value: "on_change", label: "内容变化" },
    { value: "every_match", label: "每次命中" },
  ];

  const ON_MATCH_OPTIONS = [
    { value: "stop", label: "停止调度" },
    { value: "continue", label: "继续调度" },
  ];

  const OUTPUT_MODE_OPTIONS = [
    { value: "auto", label: "自动" },
    { value: "plain", label: "普通退出码" },
    { value: "protocol", label: "JSON 协议" },
  ];

  $: runtimeOptions =
    task.runtime === "binary"
      ? [
          { value: "shell", label: "Shell" },
          { value: "python", label: "Python" },
          { value: "binary", label: "二进制" },
        ]
      : [
          { value: "shell", label: "Shell" },
          { value: "python", label: "Python" },
        ];

  let tab: "config" | "script" | "runs" | "deliveries" = initialTab;
  let copiedKey = "";
  let copiedTimer: ReturnType<typeof setTimeout> | null = null;
  let showAdvanced = false;
  let confirmDiscard = false;
  let saving = false;
  let testing = false;
  let resettingState = false;
  let testResult: TestTaskResult | null = null;
  let feedback = "";
  let feedbackIsError = false;
  let feedbackTimer: ReturnType<typeof setTimeout> | null = null;

  // Script editor state
  let scriptText = "";
  let scriptBaseline = "";
  let scriptLoadedForId = "";
  let loadingScript = false;
  let savingScript = false;
  let scriptError = "";

  // History
  let runs: RunRecord[] = [];
  let deliveries: DeliveryRecord[] = [];
  let loadingHistory = false;
  let historyInFlight = false;
  let historyQueued = false;
  let openLogIds: Record<string, boolean> = {};
  let runLogs: Record<string, string> = {};
  let loadingLogId = "";
  let openPayloadIds: Record<string, boolean> = {};
  let formattedPayloads: Record<string, string> = {};

  // Form fields
  let loadedId = "";
  let lastHistoryKey = "";
  let nextEnvId = 1;
  let name = "";
  let description = "";
  let runtime = "shell";
  let interpreter = "";
  let argsText = "";
  let envVars: EnvRow[] = [];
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
  let cronSeq = 0;

  $: if (task && task.id !== loadedId) {
    loadedId = task.id;
    tab = initialTab === "script" && task.runtime === "binary" ? "config" : initialTab;
    syncFormFromTask(task);
    testResult = null;
    feedback = "";
    confirmDiscard = false;
    openLogIds = {};
    runLogs = {};
    openPayloadIds = {};
    formattedPayloads = {};
    scriptLoadedForId = "";
    scriptText = "";
    scriptBaseline = "";
    scriptError = "";
    lastHistoryKey = `${task.id}:${task.runCount}:${task.lastRunAt}:${task.isRunning}`;
    loadHistory();
    if (task.runtime === "binary" && tab === "script") {
      tab = "config";
    } else if (tab === "script") {
      loadScript();
    }
  }

  $: if (task && task.id === loadedId) {
    const key = `${task.id}:${task.runCount}:${task.lastRunAt}:${task.isRunning}`;
    if (key !== lastHistoryKey) {
      lastHistoryKey = key;
      if (tab === "runs" || tab === "deliveries") {
        loadHistory(true);
      }
    }
  }

  $: if (kind === "cron") {
    scheduleCronPreview(cronExpr);
  } else {
    if (cronTimer) clearTimeout(cronTimer);
    cronPreviews = [];
    cronError = "";
  }

  $: configError = validateJson(configJson);
  $: scriptDirty = scriptText !== scriptBaseline;

  function envEquals(a: EnvRow[], b: EnvVar[]): boolean {
    if (a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) {
      if (a[i].key !== b[i].key || a[i].value !== b[i].value || a[i].secret !== b[i].secret) {
        return false;
      }
    }
    return true;
  }

  function eventsEqual(a: string[], b: string[]): boolean {
    if (a.length !== b.length) return false;
    const set = new Set(b);
    return a.every((v) => set.has(v));
  }

  $: isDirty = Boolean(
    task &&
      (name !== task.name ||
        description !== (task.description || "") ||
        runtime !== (task.runtime || "shell") ||
        interpreter !== (task.interpreter || "") ||
        argsText.trim() !== formatArgsLine(task.args || []).trim() ||
        !envEquals(envVars, task.env || []) ||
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
        !eventsEqual(notifyEvents, task.notifyEvents || []) ||
        notifyPolicy !== (task.notifyPolicy || "first_match") ||
        Number(notifyCooldownSeconds) !== (task.notifyCooldownSeconds || 0) ||
        configJson.trim() !== (task.configJson || "{}").trim()),
  );

  $: anyDirty = isDirty || scriptDirty;
  $: if (!anyDirty) confirmDiscard = false;

  $: showProtocolConfig =
    outputMode === "protocol" || (configJson.trim() !== "" && configJson.trim() !== "{}");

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

  $: advancedCount =
    (interpreter.trim() ? 1 : 0) +
    (argsText.trim() ? 1 : 0) +
    (workingDir.trim() ? 1 : 0) +
    envVars.length +
    (outputMode !== "auto" ? 1 : 0) +
    (showProtocolConfig ? 1 : 0);

  export function requestClose() {
    if (anyDirty && !confirmDiscard) {
      confirmDiscard = true;
      return;
    }
    dispatch("close");
  }

  onMount(() => {
    const offState = appEvents.stateChanged.on(() => {
      if (tab === "runs" || tab === "deliveries") {
        void loadHistory(true);
      }
    });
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
      offState();
      window.removeEventListener("keydown", onKey);
      if (cronTimer) clearTimeout(cronTimer);
      if (feedbackTimer) clearTimeout(feedbackTimer);
      if (copiedTimer) clearTimeout(copiedTimer);
    };
  });

  async function copyValue(key: string, text: string) {
    if (!(await copyText(text))) return;
    copiedKey = key;
    if (copiedTimer) clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => {
      if (copiedKey === key) copiedKey = "";
    }, 1500);
  }

  function formatArgsLine(args: string[]): string {
    return args.map((a) => (/[\s"']/.test(a) ? JSON.stringify(a) : a)).join(" ");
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
    envVars = (t.env || []).map((v) => ({ ...v, _id: nextEnvId++ }));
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
    showAdvanced =
      t.outputMode === "protocol" || Boolean(t.configJson && t.configJson.trim() !== "{}" && t.configJson.trim() !== "");
  }

  function switchTab(next: "config" | "script" | "runs" | "deliveries") {
    tab = next;
    feedback = "";
    if (next === "script" && task.runtime !== "binary" && scriptLoadedForId !== task.id) {
      loadScript();
    } else if (next === "runs" || next === "deliveries") {
      loadHistory();
    }
  }

  function scheduleCronPreview(expr: string) {
    if (cronTimer) clearTimeout(cronTimer);
    const trimmed = expr.trim();
    if (!trimmed) {
      cronPreviews = [];
      cronError = "请输入 Cron 表达式";
      return;
    }
    const seq = ++cronSeq;
    cronTimer = setTimeout(async () => {
      try {
        const res = await TaskService.previewCron(trimmed, 3);
        if (seq !== cronSeq) return;
        cronPreviews = res;
        cronError = "";
      } catch (err) {
        if (seq !== cronSeq) return;
        cronPreviews = [];
        cronError = formatError(err);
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
    envVars = [...envVars, { key: "", value: "", secret: false, _id: nextEnvId++ }];
  }

  function removeEnvRow(id: number) {
    envVars = envVars.filter((row) => row._id !== id);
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
    if (feedbackTimer) clearTimeout(feedbackTimer);
    if (text && !isError) {
      feedbackTimer = setTimeout(() => {
        feedback = "";
      }, 3000);
    }
  }

  async function loadScript() {
    const targetId = task.id;
    loadingScript = true;
    scriptError = "";
    try {
      const content = await TaskService.getTaskScript(targetId);
      if (task.id !== targetId) return;
      scriptText = content;
      scriptBaseline = content;
      scriptLoadedForId = targetId;
    } catch (err) {
      if (task.id === targetId) scriptError = formatError(err);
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
      setNote(formatError(err), true);
    } finally {
      savingScript = false;
    }
  }

  async function loadHistory(silent = false) {
    if (historyInFlight) {
      historyQueued = true;
      return;
    }
    const targetId = task.id;
    historyInFlight = true;
    if (!silent) loadingHistory = true;
    try {
      const [r, d] = await Promise.all([
        TaskService.listRuns(targetId, 30),
        TaskService.listDeliveries(targetId, 30),
      ]);
      if (task.id === targetId) {
        runs = r;
        deliveries = d;
      }
    } catch (err) {
      if (!silent) setNote(formatError(err), true);
    } finally {
      historyInFlight = false;
      if (!silent) loadingHistory = false;
      if (historyQueued) {
        historyQueued = false;
        void loadHistory(true);
      }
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
        env: envVars
          .filter((v) => v.key.trim() !== "")
          .map(({ key, value, secret }) => ({ key, value, secret })),
        workingDir: workingDir.trim(),
        outputMode,
        kind,
        everySeconds: Math.max(1, Number(everySeconds) || 300),
        cronExpr: kind === "cron" ? cronExpr.trim() : "",
        startAt: kind === "once" ? fromLocalDatetimeInput(startAtLocal) : "",
        onMatch,
        onError,
        errorThreshold: Math.max(1, Number(errorThreshold) || 3),
        timeoutSecond: Math.max(1, Number(timeoutSecond) || 60),
        notifyChannels: channels,
        notifyEvents,
        notifyPolicy,
        notifyCooldownSeconds: Math.max(0, Number(notifyCooldownSeconds) || 0),
        configJson: configJson.trim() || "{}",
      });
      syncFormFromTask(updated);
      dispatch("updated", "");
      setNote("配置已保存");
    } catch (err) {
      setNote(formatError(err), true);
    } finally {
      saving = false;
    }
  }

  async function testScript() {
    testing = true;
    feedback = "";
    try {
      if (scriptDirty) {
        await TaskService.saveTaskScript(task.id, scriptText);
        scriptBaseline = scriptText;
      }
      testResult = await TaskService.testTask(task.id, configJson);
    } catch (err) {
      setNote(formatError(err), true);
    } finally {
      testing = false;
    }
  }

  async function runNow() {
    feedback = "";
    try {
      if (scriptDirty) {
        await TaskService.saveTaskScript(task.id, scriptText);
        scriptBaseline = scriptText;
      }
      await TaskService.runTaskNow(task.id);
      dispatch("updated", "");
      setNote("已开始运行");
    } catch (err) {
      setNote(formatError(err), true);
    }
  }

  async function resetState() {
    resettingState = true;
    feedback = "";
    try {
      await TaskService.resetTaskState(task.id);
      dispatch("updated", "");
      setNote("运行状态已重置");
    } catch (err) {
      setNote(formatError(err), true);
    } finally {
      resettingState = false;
    }
  }

  async function openFolder() {
    try {
      await TaskService.openTaskFolder(task.id);
    } catch (err) {
      setNote(formatError(err), true);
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
      setNote(formatError(err), true);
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
      setNote(formatError(err), true);
    }
  }

  async function retryDelivery(id: string) {
    try {
      await TaskService.retryDelivery(id);
      setNote("已重新投递");
      void loadHistory(true);
    } catch (err) {
      setNote(formatError(err), true);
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
      runLogs = { ...runLogs, [runId]: `读取日志失败: ${formatError(err)}` };
    } finally {
      if (loadingLogId === runId) loadingLogId = "";
    }
  }

  function togglePayload(d: DeliveryRecord) {
    const next = !openPayloadIds[d.id];
    openPayloadIds = { ...openPayloadIds, [d.id]: next };
    if (next && formattedPayloads[d.id] === undefined) {
      try {
        formattedPayloads = { ...formattedPayloads, [d.id]: JSON.stringify(JSON.parse(d.payloadJson), null, 2) };
      } catch {
        formattedPayloads = { ...formattedPayloads, [d.id]: d.payloadJson };
      }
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
  on:click={(e) => e.currentTarget === e.target && requestClose()}
>
  <div class="drawer" role="dialog" aria-modal="true" aria-label={task.name} use:focusTrap>
    <div class="pane-header">
      <div class="pane-header-title">
        <h2>{task.name}</h2>
        <div
          class="pane-subtitle mono"
          use:tooltip={task.externalPath ? task.scriptPath : task.fileName}
        >
          {task.externalPath ? task.scriptPath : task.fileName} · {task.runtime}{#if task.version} · v{task.version}{/if}
        </div>
      </div>
      <button
        class="icon-button"
        use:tooltip={{ text: "关闭", shortcut: "Esc" }}
        aria-label="关闭"
        on:click={requestClose}
      >
        <Icons name="close" size={16} />
      </button>
    </div>

    <div class="subtabs">
      <div class="subtabs-list" role="tablist">
        <button
          role="tab"
          aria-selected={tab === "config"}
          class:active={tab === "config"}
          on:click={() => switchTab("config")}
        >
          配置
          {#if isDirty}<span class="dirty-dot" aria-label="已修改"></span>{/if}
        </button>
        {#if task.runtime !== "binary"}
          <button
            role="tab"
            aria-selected={tab === "script"}
            class:active={tab === "script"}
            on:click={() => switchTab("script")}
          >
            脚本
            {#if scriptDirty}<span class="dirty-dot" aria-label="已修改"></span>{/if}
          </button>
        {/if}
        <button
          role="tab"
          aria-selected={tab === "runs"}
          class:active={tab === "runs"}
          on:click={() => switchTab("runs")}
        >
          运行 <span class="num">({runs.length})</span>
        </button>
        <button
          role="tab"
          aria-selected={tab === "deliveries"}
          class:active={tab === "deliveries"}
          on:click={() => switchTab("deliveries")}
        >
          通知 <span class="num">({deliveries.length})</span>
        </button>
      </div>
      {#if tab === "runs" || tab === "deliveries"}
        <button
          class="icon-button"
          use:tooltip={"刷新记录"}
          aria-label="刷新记录"
          disabled={loadingHistory}
          on:click={() => loadHistory()}
        >
          <Icons name="refresh" size={14} />
        </button>
      {/if}
    </div>

    <div class="pane-body">
      {#if feedback}
        <div
          class="notice selectable {feedbackIsError ? 'error' : 'neutral'}"
          role={feedbackIsError ? "alert" : "status"}
        >
          <span class="notice-icon"><Icons name={feedbackIsError ? "x" : "check"} size={14} /></span>
          <div class="notice-body">{feedback}</div>
          <button type="button" class="toast-close" aria-label="关闭" on:click={() => (feedback = "")}>
            <Icons name="close" size={12} />
          </button>
        </div>
      {/if}

      {#if tab === "config" || tab === "script"}
        <div class="inline-actions">
          <button
            class="secondary"
            use:tooltip={"仅试运行，不记录历史也不发通知"}
            disabled={testing || Boolean(configError)}
            on:click={testScript}
          >
            <Icons name="flask" size={14} />
            {testing ? "测试中…" : "试运行"}
          </button>
          {#if task.status !== "archived"}
            <button class="secondary" disabled={task.isRunning} on:click={runNow}>
              {#if task.isRunning}
                <Icons name="spinner" size={13} />
                运行中…
              {:else}
                <Icons name="play" size={13} />
                立即运行
              {/if}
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
            <button type="button" class="toast-close" aria-label="关闭试运行结果" on:click={() => (testResult = null)}>
              <Icons name="close" size={12} />
            </button>
          </div>
        {/if}
      {/if}

      {#if tab === "config"}
        {#if task.lastError}
          <div class="notice error selectable" role="alert">
            <span class="notice-icon"><Icons name="x" size={14} /></span>
            <div class="notice-body">{task.lastError}</div>
          </div>
        {/if}

        <div class="section-block">
          <div class="field-row">
            <div class="field">
              <label for="t-name">名称</label>
              <input id="t-name" type="text" bind:value={name} />
            </div>
            <div class="field">
              <label for="t-desc">备注</label>
              <input id="t-desc" type="text" bind:value={description} />
            </div>
          </div>
          {#if task.readme}
            <div class="field">
              <span class="field-label">说明</span>
              <div class="code-box selectable">{task.readme}</div>
            </div>
          {/if}
        </div>

        <div class="section-block">
          <div class="section-label">计划</div>
          <div class="field">
            <div class="seg full" role="radiogroup" aria-label="计划方式">
              <button type="button" role="radio" aria-checked={kind === "cron"} class:active={kind === "cron"} on:click={() => (kind = "cron")}>
                Cron
              </button>
              <button type="button" role="radio" aria-checked={kind === "interval"} class:active={kind === "interval"} on:click={() => (kind = "interval")}>
                间隔
              </button>
              <button type="button" role="radio" aria-checked={kind === "once"} class:active={kind === "once"} on:click={() => (kind = "once")}>
                单次
              </button>
              <button type="button" role="radio" aria-checked={kind === "manual"} class:active={kind === "manual"} on:click={() => (kind = "manual")}>
                手动
              </button>
            </div>
          </div>

          {#if kind === "cron"}
            <div class="field">
              <label for="sched-cron">Cron（分 时 日 月 周）</label>
              <input
                id="sched-cron"
                type="text"
                class="mono"
                class:invalid={Boolean(cronError)}
                aria-invalid={Boolean(cronError)}
                bind:value={cronExpr}
                placeholder="0 9 * * *"
              />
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
                  <span>下次：</span>
                  {#each cronPreviews as ts}
                    <span class="cron-preview-pill">{ts}</span>
                  {/each}
                </div>
              {/if}
            </div>
          {:else if kind === "interval"}
            <div class="field">
              <label for="schedule-interval">执行间隔</label>
              <NumberStepper id="schedule-interval" bind:value={everySeconds} min={1} step={10} unit="秒" />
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
              <label for="schedule-start">执行时间</label>
              <DateTimeField id="schedule-start" bind:value={startAtLocal} />
            </div>
          {/if}

          <div class={onError === "pause" ? "field-row-3" : "field-row"}>
            <div class="field">
              <label for="timeout-sec">超时</label>
              <NumberStepper id="timeout-sec" bind:value={timeoutSecond} min={1} step={5} unit="秒" />
            </div>
            <div class="field">
              <label for="on-error">失败时</label>
              <SelectMenu id="on-error" bind:value={onError} options={ON_ERROR_OPTIONS} />
            </div>
            {#if onError === "pause"}
              <div class="field">
                <label for="err-th">连续次数</label>
                <NumberStepper id="err-th" bind:value={errorThreshold} min={1} max={100} unit="次" />
              </div>
            {/if}
          </div>
        </div>

        <div class="section-block">
          <div class="section-label">通知</div>
          <div class="field">
            <div class="trigger-grid">
              {#each NOTIFY_EVENT_OPTIONS as opt}
                {@const isChecked = notifyEvents.includes(opt.id)}
                <button
                  type="button"
                  role="checkbox"
                  aria-checked={isChecked}
                  class="trigger-chip"
                  class:checked={isChecked}
                  on:click={() => toggleNotifyEvent(opt.id)}
                >
                  <span class="tp-checkbox-box" aria-hidden="true">
                    {#if isChecked}
                      <Icons name="check" size={10} />
                    {/if}
                  </span>
                  <span>{opt.label}</span>
                </button>
              {/each}
            </div>
          </div>

          <div class="field">
            <div class="check-group">
              <CheckToggle bind:checked={notifyTelegram} label="Telegram" />
              <CheckToggle bind:checked={notifyBark} label="Bark" />
              <CheckToggle bind:checked={notifyWebhook} label="Webhook" />
              <CheckToggle bind:checked={notifyEmail} label="邮箱" />
            </div>
          </div>

          {#if unconfiguredChannels.length > 0}
            <div class="notice warning">
              <span class="notice-icon"><Icons name="alert" size={14} /></span>
              <div class="notice-body">{unconfiguredChannels.join("、")} 尚未配置</div>
              <button
                type="button"
                class="text-button notice-action"
                on:click={() => dispatch("openSettings", "notify")}
              >
                去配置
              </button>
            </div>
          {/if}

          {#if notifyEvents.includes("matched") || outputMode === "protocol"}
            <div class="field-row-3">
              <div class="field">
                <label for="cooldown">冷却</label>
                <NumberStepper id="cooldown" bind:value={notifyCooldownSeconds} min={0} step={30} unit="秒" />
              </div>
              <div class="field">
                <label for="notify-policy">命中去重</label>
                <SelectMenu id="notify-policy" bind:value={notifyPolicy} options={NOTIFY_POLICY_OPTIONS} />
              </div>
              <div class="field">
                <label for="on-match">命中后</label>
                <SelectMenu id="on-match" bind:value={onMatch} options={ON_MATCH_OPTIONS} />
              </div>
            </div>
          {:else}
            <div class="field">
              <label for="cooldown">冷却</label>
              <NumberStepper id="cooldown" bind:value={notifyCooldownSeconds} min={0} step={30} unit="秒" />
            </div>
          {/if}
        </div>

        <div class="section-block">
          <button
            type="button"
            class="disclosure-toggle"
            aria-expanded={showAdvanced}
            on:click={() => (showAdvanced = !showAdvanced)}
          >
            <span class="disclosure-label">
              高级选项
              {#if advancedCount > 0}
                <span class="nav-count num">{advancedCount}</span>
              {/if}
            </span>
            <span class="disclosure-chevron" class:open={showAdvanced}>
              <Icons name="chevron-down" size={14} />
            </span>
          </button>

          {#if showAdvanced}
            <div class="disclosure-body">
              <div class="field-row">
                <div class="field">
                  <label for="t-rt">运行时</label>
                  <SelectMenu id="t-rt" bind:value={runtime} options={runtimeOptions} disabled={task.runtime === "binary"} />
                </div>
                <div class="field">
                  <label for="t-mode">输出解析</label>
                  <SelectMenu id="t-mode" bind:value={outputMode} options={OUTPUT_MODE_OPTIONS} />
                </div>
              </div>

              {#if runtime !== "binary"}
                <div class="field">
                  <label for="t-interp">解释器</label>
                  <input
                    id="t-interp"
                    type="text"
                    class="mono"
                    bind:value={interpreter}
                    placeholder={runtime === "python" ? "uv run 或 .venv/bin/python" : "/bin/bash"}
                  />
                </div>
              {/if}

              <div class="field-row">
                <div class="field">
                  <label for="t-args">参数</label>
                  <input id="t-args" type="text" class="mono" bind:value={argsText} placeholder='--env prod "value"' />
                </div>
                <div class="field">
                  <label for="t-cwd">工作目录</label>
                  <input id="t-cwd" type="text" class="mono" bind:value={workingDir} placeholder="默认任务目录" />
                </div>
              </div>

              <div class="field">
                <div class="section-head">
                  <span class="field-label">环境变量</span>
                  <button type="button" class="text-button" on:click={addEnvRow}>+ 添加</button>
                </div>
                {#if envVars.length > 0}
                  <div class="env-list">
                    {#each envVars as row (row._id)}
                      <div class="env-row">
                        <input type="text" class="mono" aria-label="变量名" bind:value={row.key} placeholder="KEY" />
                        {#if row.secret}
                          <input type="password" class="mono" aria-label="变量值" bind:value={row.value} placeholder="VALUE" />
                        {:else}
                          <input type="text" class="mono" aria-label="变量值" bind:value={row.value} placeholder="VALUE" />
                        {/if}
                        <CheckToggle bind:checked={row.secret} label="脱敏" compact />
                        <button type="button" class="icon-button" aria-label="删除变量" on:click={() => removeEnvRow(row._id)}>
                          <Icons name="close" size={13} />
                        </button>
                      </div>
                    {/each}
                  </div>
                {/if}
              </div>

              {#if showProtocolConfig}
                <div class="field">
                  <div class="section-head">
                    <label for="t-json">协议配置 JSON</label>
                    <button type="button" class="text-button" on:click={formatConfigJson}>格式化</button>
                  </div>
                  <textarea
                    id="t-json"
                    class="mono"
                    class:invalid={Boolean(configError)}
                    aria-invalid={Boolean(configError)}
                    rows="4"
                    spellcheck="false"
                    bind:value={configJson}
                  ></textarea>
                  {#if configError}<p class="hint err-text">{configError}</p>{/if}
                </div>
              {/if}
            </div>
          {/if}
        </div>

        <div class="section-block">
          <div class="inline-actions inline-actions-flush">
            {#if !webMode}
              <button type="button" class="secondary" on:click={openFolder}>
                <Icons name="folder" size={13} />
                目录
              </button>
            {/if}
            {#if !task.externalPath}
              <button type="button" class="secondary" on:click={exportPkg}>
                <Icons name="download" size={13} />
                导出
              </button>
            {/if}
            {#if hasPersistedState}
              <button type="button" class="secondary" disabled={resettingState} on:click={resetState}>
                <Icons name="rotate-ccw" size={13} />
                {resettingState ? "重置中…" : "重置状态"}
              </button>
            {/if}
            <button type="button" class="secondary" on:click={archiveOrRestore}>
              <Icons name="archive" size={13} />
              {task.status === "archived" ? "恢复" : "归档"}
            </button>
            {#if task.status === "archived"}
              <button type="button" class="danger-button" on:click={() => dispatch("requestDelete", task)}>
                <Icons name="trash" size={13} />
                删除
              </button>
            {/if}
          </div>
        </div>
      {:else if tab === "script"}
        {#if loadingScript}
          <p class="hint">加载中…</p>
        {:else if scriptError}
          <div class="notice error" role="alert">
            <span class="notice-icon"><Icons name="x" size={14} /></span>
            <div class="notice-body">{scriptError}</div>
          </div>
        {:else}
          <div class="field">
            <div class="script-toolbar">
              <span class="hint mono">{task.fileName}</span>
              <button
                type="button"
                class="text-button"
                on:click={() => copyValue("script", scriptText)}
              >
                <Icons name={copiedKey === "script" ? "check" : "copy"} size={12} />
                {copiedKey === "script" ? "已复制" : "复制代码"}
              </button>
            </div>
            <textarea
              class="script-editor tall mono"
              aria-label="脚本代码"
              spellcheck="false"
              bind:value={scriptText}
              on:keydown={(e) => handleEditorTab(e, () => scriptText, (v) => (scriptText = v))}
            ></textarea>
          </div>
        {/if}
      {:else if tab === "runs"}
        {#if loadingHistory && runs.length === 0}
          <p class="hint">加载中…</p>
        {:else if runs.length === 0}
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
                    <span class="exit-pill num" class:err={r.exitCode !== 0}>exit {r.exitCode}</span>
                    <span class="record-meta num">{r.durationMs}ms</span>
                  </div>
                  <span class="record-meta num">{formatTime(r.startedAt)}</span>
                </div>
                {#if r.summary}<div class="record-text selectable">{r.summary}</div>{/if}
                {#if r.error}<div class="record-text err-text selectable">{r.error}</div>{/if}
                {#if r.stderrExcerpt && !openLogIds[r.id]}
                  <div class="code-box compact selectable">{r.stderrExcerpt}</div>
                {/if}
                {#if r.logPath}
                  <div class="record-actions">
                    <button type="button" class="text-button" on:click={() => toggleFullLog(r.id)}>
                      <Icons name="file-text" size={12} />
                      {openLogIds[r.id] ? "收起日志" : "完整日志"}
                    </button>
                  </div>
                  {#if openLogIds[r.id]}
                    <div class="code-box-wrap">
                      <div class="code-box selectable">
                        {loadingLogId === r.id ? "加载中…" : runLogs[r.id] || "(空日志)"}
                      </div>
                      {#if runLogs[r.id]}
                        <button
                          type="button"
                          class="code-copy-btn"
                          class:copied={copiedKey === `log-${r.id}`}
                          aria-label="复制日志"
                          use:tooltip={copiedKey === `log-${r.id}` ? "已复制" : "复制日志"}
                          on:click={() => copyValue(`log-${r.id}`, runLogs[r.id])}
                        >
                          <Icons name={copiedKey === `log-${r.id}` ? "check" : "copy"} size={12} />
                        </button>
                      {/if}
                    </div>
                  {/if}
                {/if}
              </div>
            {/each}
          </div>
        {/if}
      {:else if tab === "deliveries"}
        {#if loadingHistory && deliveries.length === 0}
          <p class="hint">加载中…</p>
        {:else if deliveries.length === 0}
          <p class="hint">暂无通知记录</p>
        {:else}
          <div class="record-list">
            {#each deliveries as d (d.id)}
              {@const b = deliveryBadge(d.status)}
              <div class="record-item">
                <div class="record-head">
                  <div class="record-title">
                    <span class="status-mark {b.cls}"><Icons name={b.icon} size={12} /></span>
                    <span>{channelLabel(d.channel)}</span>
                    <span class="record-meta num">{b.label} · {d.attempts}/{d.maxAttempts}</span>
                  </div>
                  <span class="record-meta num">{formatTime(d.createdAt)}</span>
                </div>
                {#if d.lastError}<div class="record-text err-text selectable">{d.lastError}</div>{/if}
                <div class="record-actions">
                  <button type="button" class="text-button" on:click={() => togglePayload(d)}>
                    {openPayloadIds[d.id] ? "收起详情" : "查看详情"}
                  </button>
                  {#if d.status === "failed"}
                    <button type="button" class="text-button" on:click={() => retryDelivery(d.id)}>
                      重试
                    </button>
                  {/if}
                </div>
                {#if openPayloadIds[d.id]}
                  <div class="code-box selectable">{formattedPayloads[d.id] ?? d.payloadJson}</div>
                {/if}
              </div>
            {/each}
          </div>
        {/if}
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
        <span class="hint">
          {#if anyDirty}未保存{/if}
        </span>
        <div class="footer-group">
          <button class="secondary" on:click={requestClose}>关闭</button>
          {#if tab === "script"}
            <button class="primary" disabled={savingScript || !scriptDirty} on:click={saveScript}>
              {savingScript ? "保存中…" : "保存脚本"}
            </button>
          {:else if tab === "config"}
            <button class="primary" disabled={saving || !isDirty || Boolean(configError) || Boolean(cronError)} on:click={save}>
              {saving ? "保存中…" : "保存"}
            </button>
          {/if}
        </div>
      {/if}
    </div>
  </div>
</div>
