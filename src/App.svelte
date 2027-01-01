<script lang="ts">
  import { onMount } from "svelte";
  import CreateTaskModal from "./CreateTaskModal.svelte";
  import Icons from "./Icons.svelte";
  import SettingsDialog from "./SettingsDialog.svelte";
  import TaskDrawer from "./TaskDrawer.svelte";
  import UpdateDialog from "./UpdateDialog.svelte";
  import ContextMenu, { type ContextMenuItem } from "./components/ContextMenu.svelte";
  import {
    TaskService,
    events as appEvents,
    type AppSettings,
    type Task,
    type TraySummary,
    type UpdateInfo,
  } from "./mygo";
  import { copyText, focusTrap, formatError, shortcutHint, tooltip } from "./ui";

  const webMode = typeof window !== "undefined" && window.__TASKPOD_WEB__ === true;

  let tasks: Task[] = [];
  let summary: TraySummary = {
    activeCount: 0,
    runningCount: 0,
    matchedCount: 0,
    errorCount: 0,
    pausedCount: 0,
    manualCount: 0,
    totalCount: 0,
  };

  const stats = [
    { filter: "active", label: "定时中", icon: "clock", count: "activeCount" },
    { filter: "running", label: "运行中", icon: "activity", count: "runningCount" },
    { filter: "matched", label: "已命中", icon: "circle-check", count: "matchedCount" },
    { filter: "error", label: "异常", icon: "alert", count: "errorCount" },
  ] as const;

  let settings: AppSettings | null = null;
  let view: "active" | "archived" = "active";
  let statusFilter: "all" | "active" | "running" | "matched" | "error" = "all";
  let runtimeFilter: "all" | "shell" | "python" | "binary" = "all";
  let searchQuery = "";
  let searchInput: HTMLInputElement | null = null;
  let selectedId: string | null = null;
  let drawerInitialTab: "config" | "script" | "runs" | "deliveries" = "config";
  let focusedIndex = -1;

  // Row context menu state
  let ctxOpen = false;
  let ctxX = 0;
  let ctxY = 0;
  let ctxTask: Task | null = null;

  let showSettings = false;
  let settingsTab: "notify" | "proxy" | "general" = "general";
  let showCreateModal = false;
  let createModalTab: "script" | "import" | "binary" = "script";
  let pendingDropFile: File | null = null;
  let showUpdateDialog = false;
  let updateAutoCheck = true;
  let updateInstalling = false;
  let updateInfo: UpdateInfo | null = null;
  let pendingDelete: Task | null = null;
  let deleting = false;

  let dragging = false;
  let dragDepth = 0;

  let message = "";
  let messageIsError = false;
  let toastTimer: ReturnType<typeof setTimeout> | null = null;
  let batchBusy = false;

  let refreshInFlight = false;
  let manualRefreshing = false;
  let refreshQueued = false;
  let pollErrorShown = false;
  let lastRevision = 0;
  let clockNow = Date.now();
  let drawerRef: { requestClose: () => void } | null = null;
  let settingsRef: { requestClose: () => void } | null = null;

  $: activeTasks = tasks.filter((t) => t.status !== "archived");
  $: archivedTasks = tasks.filter((t) => t.status === "archived");
  $: viewTasks = view === "archived" ? archivedTasks : activeTasks;
  $: selected = selectedId ? tasks.find((t) => t.id === selectedId) ?? null : null;
  $: distinctRuntimes = Array.from(new Set(viewTasks.map((t) => t.runtime || "shell")));

  $: visibleTasks = viewTasks.filter((task) => {
    if (view === "active" && statusFilter !== "all") {
      if (statusFilter === "active" && task.status !== "active") return false;
      if (statusFilter === "running" && !task.isRunning) return false;
      if (
        statusFilter === "matched" &&
        task.status !== "matched_stopped" &&
        !(task.status === "active" && task.lastStatus === "matched")
      ) {
        return false;
      }
      if (statusFilter === "error" && task.status !== "error_paused" && task.lastStatus !== "error") {
        return false;
      }
    }
    if (runtimeFilter !== "all" && (task.runtime || "shell") !== runtimeFilter) {
      return false;
    }
    const q = searchQuery.trim().toLowerCase();
    if (!q) return true;
    return (
      task.name.toLowerCase().includes(q) ||
      task.fileName.toLowerCase().includes(q) ||
      task.runtime.toLowerCase().includes(q) ||
      (task.description || "").toLowerCase().includes(q) ||
      (task.lastSummary || "").toLowerCase().includes(q) ||
      (task.lastError || "").toLowerCase().includes(q)
    );
  });

  $: if (focusedIndex >= visibleTasks.length) {
    focusedIndex = visibleTasks.length - 1;
  }

  $: ctxItems = buildContextItems(ctxTask);

  function applyTheme(theme: string) {
    const root = document.documentElement;
    if (theme === "light" || theme === "dark") {
      root.setAttribute("data-theme", theme);
    } else {
      root.removeAttribute("data-theme");
    }
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      const dark =
        theme === "dark" ||
        (theme !== "light" && window.matchMedia?.("(prefers-color-scheme: dark)").matches);
      meta.setAttribute("content", dark ? "#1a1a1e" : "#f4f4f6");
    }
  }

  onMount(() => {
    refresh(true);
    loadMeta();

    // Instant push sync from Go (MyGo event on desktop, SSE on web).
    const offState = appEvents.stateChanged.on((rev) => {
      if (rev !== lastRevision) void refresh(false);
    });

    // Low-frequency fallback sync in case a web proxy drops SSE silently.
    const fallbackTimer = setInterval(() => {
      if (!document.hidden) void refresh(false);
    }, 30000);

    // Local-only countdown tick (zero backend calls) while scheduled tasks are active.
    const clockTimer = setInterval(() => {
      if (!document.hidden && summary.activeCount > 0) {
        clockNow = Date.now();
      }
    }, 10000);

    const onVisibility = () => {
      if (!document.hidden) {
        clockNow = Date.now();
        void refresh(false);
      }
    };
    document.addEventListener("visibilitychange", onVisibility);

    const mq = window.matchMedia?.("(prefers-color-scheme: dark)");
    const onSchemeChange = () => applyTheme(settings?.theme || "system");
    mq?.addEventListener?.("change", onSchemeChange);

    const offTray = appEvents.trayAction.on((action) => {
      if (action === "create" || action === "import") {
        openCreateModal(action === "import" ? "import" : "script");
      } else if (action === "settings") {
        openSettings();
      } else if (action === "update") {
        openUpdateDialog(true);
      }
    });

    const onKey = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName;
      const editing = tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
      if (e.key === "Escape") {
        if (ctxOpen) {
          ctxOpen = false;
        } else if (pendingDelete && !deleting) {
          pendingDelete = null;
        } else if (showCreateModal) {
          closeCreateModal();
        } else if (showUpdateDialog && !updateInstalling) {
          showUpdateDialog = false;
        } else if (showSettings) {
          settingsRef ? settingsRef.requestClose() : closeSettings();
        } else if (selectedId) {
          drawerRef ? drawerRef.requestClose() : (selectedId = null);
        } else if (focusedIndex >= 0) {
          focusedIndex = -1;
        }
        return;
      }
      const overlayOpen = Boolean(showCreateModal || showSettings || showUpdateDialog || selectedId || pendingDelete || ctxOpen);
      if (e.key === "/" && !editing && !overlayOpen) {
        if (searchInput) {
          e.preventDefault();
          searchInput.focus();
        }
        return;
      }
      if (!editing && !overlayOpen && !e.metaKey && !e.ctrlKey && !e.altKey && visibleTasks.length > 0) {
        if (e.key === "ArrowDown" || e.key === "j") {
          e.preventDefault();
          focusedIndex = focusedIndex < 0 ? 0 : Math.min(visibleTasks.length - 1, focusedIndex + 1);
          return;
        }
        if (e.key === "ArrowUp" || e.key === "k") {
          e.preventDefault();
          focusedIndex = focusedIndex <= 0 ? 0 : focusedIndex - 1;
          return;
        }
        if (e.key === "Enter" && focusedIndex >= 0 && visibleTasks[focusedIndex]) {
          e.preventDefault();
          openTask(visibleTasks[focusedIndex], "config");
          return;
        }
        if (e.key === " " && focusedIndex >= 0 && visibleTasks[focusedIndex]) {
          const target = visibleTasks[focusedIndex];
          if (view === "active" && target.schedule.kind !== "manual") {
            e.preventDefault();
            void toggle(target);
            return;
          }
        }
      }
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey) {
        const k = e.key.toLowerCase();
        if (k === ",") {
          e.preventDefault();
          openSettings();
        } else if (k === "k" && !editing && searchInput) {
          e.preventDefault();
          searchInput.focus();
        } else if (!webMode && k === "n" && !editing) {
          e.preventDefault();
          openCreateModal("script");
        } else if (!webMode && k === "i" && !editing) {
          e.preventDefault();
          openCreateModal("import");
        } else if (!webMode && k === "r" && !editing) {
          e.preventDefault();
          refresh(true);
        }
      }
    };
    window.addEventListener("keydown", onKey);

    return () => {
      clearInterval(fallbackTimer);
      clearInterval(clockTimer);
      document.removeEventListener("visibilitychange", onVisibility);
      offState();
      offTray();
      mq?.removeEventListener?.("change", onSchemeChange);
      window.removeEventListener("keydown", onKey);
      if (toastTimer) clearTimeout(toastTimer);
    };
  });

  async function loadMeta() {
    try {
      settings = await TaskService.getSettings();
      applyTheme(settings.theme);
      if (settings.autoCheckUpdates) {
        TaskService.checkForUpdate()
          .then((info) => {
            updateInfo = info;
          })
          .catch(() => {});
      }
    } catch {
      // Ignore transient startup errors.
    }
  }

  async function refresh(manual = false) {
    if (refreshInFlight) {
      refreshQueued = true;
      return;
    }
    refreshInFlight = true;
    if (manual) manualRefreshing = true;
    try {
      const dash = await TaskService.getDashboard();
      if (manual || dash.revision !== lastRevision) {
        lastRevision = dash.revision;
        tasks = dash.tasks;
        summary = dash.summary;
        clockNow = Date.now();
      }
      if (pollErrorShown) {
        pollErrorShown = false;
        if (messageIsError) dismissToast();
      }
    } catch (err) {
      if (manual || !pollErrorShown) {
        pollErrorShown = true;
        setToast(formatError(err), true);
      }
    } finally {
      refreshInFlight = false;
      manualRefreshing = false;
      if (refreshQueued) {
        refreshQueued = false;
        void refresh(false);
      }
    }
  }

  function openTask(task: Task, tab: "config" | "script" | "runs" | "deliveries" = "config") {
    drawerInitialTab = tab === "script" && task.runtime === "binary" ? "config" : tab;
    selectedId = task.id;
  }

  function openRowMenu(task: Task, x: number, y: number) {
    ctxTask = task;
    ctxX = x;
    ctxY = y;
    ctxOpen = true;
  }

  function openRowMenuFromButton(e: MouseEvent, task: Task) {
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    openRowMenu(task, rect.right - 188, rect.bottom + 4);
  }

  function buildContextItems(task: Task | null): ContextMenuItem[] {
    if (!task) return [];
    if (task.status === "archived") {
      return [
        { id: "runs", label: "查看运行记录", icon: "file-text" },
        { id: "restore", label: "恢复任务", icon: "rotate-ccw" },
        { id: "sep-1", separator: true },
        { id: "delete", label: "永久删除…", icon: "trash", danger: true },
      ];
    }
    const items: ContextMenuItem[] = [
      { id: "run", label: task.isRunning ? "正在运行…" : "立即运行", icon: "play", disabled: task.isRunning },
    ];
    if (task.schedule.kind !== "manual") {
      items.push({
        id: "toggle",
        label: task.status === "active" ? "暂停定时" : "启用定时",
        icon: task.status === "active" ? "pause-bars" : "play",
      });
    }
    items.push({ id: "sep-1", separator: true });
    if (task.runtime !== "binary") {
      items.push({ id: "script", label: "编辑脚本", icon: "code" });
    }
    items.push({ id: "runs", label: "运行记录", icon: "file-text" });
    if (task.lastSummary || task.lastError) {
      items.push({ id: "copy", label: "复制最新结果", icon: "copy" });
    }
    if (!webMode) {
      items.push({ id: "folder", label: "在访达中显示", icon: "folder" });
    }
    items.push({ id: "sep-2", separator: true });
    items.push({ id: "archive", label: "归档任务", icon: "archive", danger: true });
    return items;
  }

  async function handleContextAction(action: string) {
    const task = ctxTask;
    if (!task) return;
    if (action === "run") {
      await run(task);
    } else if (action === "toggle") {
      await toggle(task);
    } else if (action === "script") {
      openTask(task, "script");
    } else if (action === "runs") {
      openTask(task, "runs");
    } else if (action === "copy") {
      const ok = await copyText(formatResultText(task));
      if (ok) setToast("已复制最新结果");
    } else if (action === "folder") {
      try {
        await TaskService.openTaskFolder(task.id);
      } catch (err) {
        setToast(formatError(err), true);
      }
    } else if (action === "archive") {
      try {
        await TaskService.archiveTask(task.id);
        if (selectedId === task.id) selectedId = null;
        setToast(`已归档「${task.name}」`);
        await refresh(true);
      } catch (err) {
        setToast(formatError(err), true);
      }
    } else if (action === "restore") {
      await restore(task);
    } else if (action === "delete") {
      pendingDelete = task;
    }
  }

  async function openSettings(tab: "notify" | "proxy" | "general" = "general") {
    settingsTab = tab;
    if (!settings) {
      try {
        settings = await TaskService.getSettings();
      } catch (err) {
        setToast(formatError(err), true);
        return;
      }
    }
    showSettings = true;
  }

  function closeSettings() {
    showSettings = false;
    if (settings) applyTheme(settings.theme);
  }

  function openUpdateDialog(forceCheck = false) {
    updateAutoCheck = forceCheck || !updateInfo;
    if (forceCheck) updateInfo = null;
    showUpdateDialog = true;
  }

  function setToast(text: string, isErr = false) {
    message = text;
    messageIsError = isErr;
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      message = "";
    }, isErr ? 5500 : 3200);
  }

  function dismissToast() {
    if (toastTimer) clearTimeout(toastTimer);
    message = "";
  }

  function switchView(next: "active" | "archived") {
    view = next;
    statusFilter = "all";
    runtimeFilter = "all";
    focusedIndex = -1;
  }

  function toggleFilter(next: "active" | "running" | "matched" | "error") {
    statusFilter = statusFilter === next ? "all" : next;
  }

  function openCreateModal(tab: "script" | "import" | "binary" = "script", file: File | null = null) {
    createModalTab = file ? "import" : tab;
    pendingDropFile = file;
    showCreateModal = true;
  }

  function closeCreateModal() {
    showCreateModal = false;
    pendingDropFile = null;
  }

  async function onTaskCreated(task: Task) {
    closeCreateModal();
    view = "active";
    statusFilter = "all";
    selectedId = task.id;
    setToast(`已添加「${task.name}」`);
    await refresh(true);
  }

  function onDragEnter(e: DragEvent) {
    if (!e.dataTransfer?.types.includes("Files")) return;
    e.preventDefault();
    dragDepth += 1;
    dragging = true;
  }

  function onDragOver(e: DragEvent) {
    if (!e.dataTransfer?.types.includes("Files")) return;
    e.preventDefault();
  }

  function onDragLeave(e: DragEvent) {
    if (!e.dataTransfer?.types.includes("Files")) return;
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) dragging = false;
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    dragDepth = 0;
    dragging = false;
    const file = e.dataTransfer?.files?.[0];
    if (!file) return;
    openCreateModal("import", file);
  }

  async function toggle(task: Task) {
    try {
      const next = task.status !== "active";
      await TaskService.setTaskActive(task.id, next);
      await refresh(true);
    } catch (err) {
      setToast(formatError(err), true);
    }
  }

  async function run(task: Task) {
    try {
      await TaskService.runTaskNow(task.id);
      setToast(`开始运行「${task.name}」`);
      await refresh(true);
    } catch (err) {
      setToast(formatError(err), true);
    }
  }

  async function restore(task: Task) {
    try {
      await TaskService.restoreTask(task.id);
      setToast(`已恢复「${task.name}」`);
      await refresh(true);
    } catch (err) {
      setToast(formatError(err), true);
    }
  }

  async function confirmDelete() {
    if (!pendingDelete || deleting) return;
    deleting = true;
    const target = pendingDelete;
    try {
      await TaskService.deleteTask(target.id);
      if (selectedId === target.id) selectedId = null;
      pendingDelete = null;
      setToast(`已永久删除「${target.name}」`);
      await refresh(true);
    } catch (err) {
      setToast(formatError(err), true);
    } finally {
      deleting = false;
    }
  }

  async function pauseAll() {
    batchBusy = true;
    try {
      await TaskService.pauseAllTasks();
      setToast("已暂停全部定时任务");
      await refresh(true);
    } catch (err) {
      setToast(formatError(err), true);
    } finally {
      batchBusy = false;
    }
  }

  async function resumeAll() {
    batchBusy = true;
    try {
      await TaskService.resumeAllTasks();
      setToast("已恢复全部定时任务");
      await refresh(true);
    } catch (err) {
      setToast(formatError(err), true);
    } finally {
      batchBusy = false;
    }
  }

  function formatInterval(sec: number) {
    if (!sec) return "—";
    if (sec < 60) return `每 ${sec} 秒`;
    if (sec % 3600 === 0) return `每 ${sec / 3600} 小时`;
    if (sec % 60 === 0) return `每 ${sec / 60} 分钟`;
    return `每 ${sec} 秒`;
  }

  function formatSchedule(task: Task) {
    switch (task.schedule.kind) {
      case "manual":
        return "手动";
      case "once":
        return "单次";
      case "cron":
        return `Cron ${task.schedule.cronExpr}`;
      default:
        return formatInterval(task.schedule.everySeconds);
    }
  }

  function runtimeBadge(rt: string): { label: string; cls: string } {
    if (rt === "python") return { label: "PY", cls: "py" };
    if (rt === "binary") return { label: "BIN", cls: "bin" };
    return { label: "SH", cls: "sh" };
  }

  function formatTime(value: string) {
    if (!value || value.startsWith("0001-")) return "尚未运行";
    const d = new Date(value);
    if (Number.isNaN(d.getTime())) return "尚未运行";
    return d.toLocaleTimeString("zh-CN", { hour12: false });
  }

  function formatResultText(task: Task): string {
    if (task.lastStatus === "error" && task.lastError) return task.lastError;
    if (task.lastSummary) return task.lastSummary;
    if (task.runCount > 0 || (task.lastRunAt && !task.lastRunAt.startsWith("0001-"))) {
      return "执行完成";
    }
    return "尚未运行";
  }

  function formatNextRun(task: Task, nowMs: number) {
    if (task.status !== "active" || task.schedule.kind === "manual" || !task.nextRunAt || task.nextRunAt.startsWith("0001-")) {
      return "";
    }
    const ms = new Date(task.nextRunAt).getTime() - nowMs;
    if (Number.isNaN(ms)) return "";
    if (ms <= 0) return "即将运行";
    const sec = Math.ceil(ms / 1000);
    if (sec < 60) return `${sec} 秒后`;
    const min = Math.ceil(sec / 60);
    if (min < 60) return `${min} 分钟后`;
    const hr = Math.floor(min / 60);
    return `${hr} 小时后`;
  }

  function channelShort(c: string) {
    if (c === "telegram") return "Telegram";
    if (c === "bark") return "Bark";
    if (c === "webhook") return "Webhook";
    if (c === "email") return "邮箱";
    return c;
  }

  type StatusIcon = "dot" | "check" | "pause" | "x" | "archive" | "play";
  function statusInfo(task: Task): { icon: StatusIcon; cls: string; label: string } {
    if (task.isRunning) return { icon: "dot", cls: "running", label: "运行中" };
    if (task.status === "archived") return { icon: "archive", cls: "", label: "已归档" };
    if (task.status === "error_paused") return { icon: "x", cls: "error", label: "错误已暂停" };
    if (task.status === "matched_stopped") return { icon: "check", cls: "matched", label: "已命中停止" };
    if (task.status === "completed") return { icon: "check", cls: "", label: "已完成" };
    if (task.schedule.kind === "manual") {
      if (task.lastStatus === "error") return { icon: "x", cls: "error", label: "上次失败" };
      return { icon: "play", cls: "", label: "手动" };
    }
    if (task.status === "active") {
      if (task.lastStatus === "error") return { icon: "x", cls: "error", label: "上次失败" };
      if (task.lastStatus === "matched") return { icon: "check", cls: "matched", label: "已命中" };
      return { icon: "dot", cls: "active", label: "定时中" };
    }
    return { icon: "pause", cls: "", label: "已暂停" };
  }
</script>

<svelte:head><title>TaskPod</title></svelte:head>
<svelte:window
  on:dragenter={onDragEnter}
  on:dragover={onDragOver}
  on:dragleave={onDragLeave}
  on:drop={onDrop}
/>

<div class="header-band">
  <header class="topbar">
    <div class="brand">
      <span class="brand-mark" aria-hidden="true">
        <Icons name="logo" size={19} />
      </span>
      taskpod
    </div>

    <nav class="nav" aria-label="主导航">
      <button aria-pressed={view === "active"} on:click={() => switchView("active")}>
        任务
        {#if activeTasks.length > 0}<span class="nav-count num">{activeTasks.length}</span>{/if}
      </button>
      <button aria-pressed={view === "archived"} on:click={() => switchView("archived")}>
        已归档
        {#if archivedTasks.length > 0}<span class="nav-count num">{archivedTasks.length}</span>{/if}
      </button>
    </nav>

    <div class="actions">
      {#if updateInfo?.hasUpdate}
        <button
          class="pill-badge accent update-pill"
          use:tooltip={"查看更新"}
          on:click={() => openUpdateDialog(false)}
        >
          <span class="new-dot" aria-hidden="true"></span>
          v{updateInfo.latestVersion}
        </button>
      {/if}
      <button
        class="icon-button"
        class:icon-spin={manualRefreshing}
        use:tooltip={webMode ? "刷新" : { text: "刷新", shortcut: shortcutHint("R") }}
        aria-label="刷新"
        on:click={() => refresh(true)}
      >
        <Icons name="refresh" size={15} />
      </button>
      <button
        class="icon-button"
        class:active={showSettings}
        use:tooltip={{ text: "设置", shortcut: shortcutHint(",") }}
        aria-label="设置"
        on:click={() => openSettings()}
      >
        <Icons name="settings" size={15} />
      </button>
      <button
        class="primary"
        use:tooltip={webMode ? "新建任务" : { text: "新建任务", shortcut: shortcutHint("N") }}
        on:click={() => openCreateModal("script")}
      >
        <Icons name="plus" size={14} />
        新建
      </button>
    </div>
  </header>
</div>

<main class="shell">
  {#if view === "active" && activeTasks.length > 0}
    <section class="kpi-grid" aria-label="任务状态统计">
      {#each stats as stat}
        {@const countVal = summary[stat.count]}
        {@const failed = stat.filter === "error" && countVal > 0}
        {@const isActive = stat.filter === "active" && countVal > 0}
        {@const isRunning = stat.filter === "running" && countVal > 0}
        {@const isMatched = stat.filter === "matched" && countVal > 0}
        <button
          class="kpi-tile"
          aria-pressed={statusFilter === stat.filter}
          on:click={() => toggleFilter(stat.filter)}
        >
          <span class="kpi-label">
            {stat.label}
            <span
              class:err-text={failed}
              class:kpi-icon-ok={isActive}
              class:kpi-icon-accent={isRunning || isMatched}
            >
              <Icons name={failed ? "x" : stat.icon} size={14} />
            </span>
          </span>
          <span class="kpi-value-row">
            <span class="kpi-value num" class:err-text={failed}>
              {countVal}
            </span>
            {#if isRunning}
              <span class="kpi-pulse" aria-hidden="true"></span>
            {/if}
          </span>
        </button>
      {/each}
    </section>
  {/if}

  {#if viewTasks.length > 0}
    <section class="control-bar">
      <div class="control-left">
        <div class="search-box">
          <span class="search-icon" aria-hidden="true">
            <Icons name="search" size={13} />
          </span>
          <input
            bind:this={searchInput}
            type="text"
            bind:value={searchQuery}
            placeholder="搜索任务、脚本或结果…"
            aria-label="搜索任务"
          />
          {#if searchQuery}
            <button
              class="search-clear"
              aria-label="清空搜索"
              on:click={() => (searchQuery = "")}
            >
              <Icons name="close" size={12} />
            </button>
          {:else}
            <span class="search-kbd" aria-hidden="true">/</span>
          {/if}
        </div>

        {#if distinctRuntimes.length > 1}
          <div class="runtime-pills" role="group" aria-label="按运行时筛选">
            <button
              type="button"
              class:active={runtimeFilter === "all"}
              on:click={() => (runtimeFilter = "all")}
            >
              全部
            </button>
            {#if distinctRuntimes.includes("shell")}
              <button
                type="button"
                class:active={runtimeFilter === "shell"}
                on:click={() => (runtimeFilter = "shell")}
              >
                SH
              </button>
            {/if}
            {#if distinctRuntimes.includes("python")}
              <button
                type="button"
                class:active={runtimeFilter === "python"}
                on:click={() => (runtimeFilter = "python")}
              >
                PY
              </button>
            {/if}
            {#if distinctRuntimes.includes("binary")}
              <button
                type="button"
                class:active={runtimeFilter === "binary"}
                on:click={() => (runtimeFilter = "binary")}
              >
                BIN
              </button>
            {/if}
          </div>
        {/if}
      </div>

      <div class="control-right">
        {#if (statusFilter !== "all" || runtimeFilter !== "all" || searchQuery) && visibleTasks.length > 0}
          <button
            class="text-button"
            on:click={() => {
              statusFilter = "all";
              runtimeFilter = "all";
              searchQuery = "";
            }}
          >
            清除筛选
          </button>
        {/if}
        {#if view === "active"}
          {#if summary.activeCount > 0}
            <button class="text-button" disabled={batchBusy} on:click={pauseAll}>
              <Icons name="pause-bars" size={13} />
              全部暂停
            </button>
          {/if}
          {#if summary.pausedCount > 0 || summary.errorCount > 0}
            <button class="text-button" disabled={batchBusy} on:click={resumeAll}>
              <Icons name="play" size={13} />
              全部恢复
            </button>
          {/if}
        {/if}
      </div>
    </section>
  {/if}

  {#if visibleTasks.length === 0}
    <section class="card empty">
      {#if viewTasks.length > 0}
        <p class="empty-title">没有匹配的任务</p>
        <button
          class="secondary"
          on:click={() => {
            statusFilter = "all";
            runtimeFilter = "all";
            searchQuery = "";
          }}
        >
          清除筛选
        </button>
      {:else if view === "active"}
        <p class="empty-title">还没有任务</p>
        <p class="empty-hint">拖入脚本、程序或 .zip 包即可导入</p>
        <button class="secondary" on:click={() => openCreateModal("script")}>
          <Icons name="plus" size={14} />
          新建任务
        </button>
      {:else}
        <p class="empty-title">暂无归档任务</p>
      {/if}
    </section>
  {:else}
    <section class="card">
      {#each visibleTasks as task, idx (task.id)}
        {@const st = statusInfo(task)}
        {@const rt = runtimeBadge(task.runtime)}
        {@const nextText = formatNextRun(task, clockNow)}
        {@const resultText = formatResultText(task)}
        <article
          class="event-row"
          class:archived-row={view === "archived"}
          class:selected={selectedId === task.id}
          class:kb-focus={focusedIndex === idx && selectedId !== task.id}
          on:contextmenu|preventDefault={(e) => openRowMenu(task, e.clientX, e.clientY)}
        >
          <button
            type="button"
            class="event-main"
            aria-label={`查看任务 ${task.name}`}
            on:click={() => {
              focusedIndex = idx;
              openTask(task, "config");
            }}
          >
            <div class="status-mark {st.cls}" use:tooltip={st.label}>
              {#if task.isRunning}
                <Icons name="spinner" size={14} />
              {:else}
                <Icons name={st.icon} size={14} />
              {/if}
            </div>

            <div class="event-copy">
              <div class="event-title-line">
                <span class="runtime-tag {rt.cls}">{rt.label}</span>
                <span class="event-name">{task.name}</span>
                <span class="event-entry mono">{task.fileName}</span>
              </div>
              <div class="event-meta num">
                <span>{formatSchedule(task)}</span>
                <span>{st.label}</span>
                {#if nextText}<span>{nextText}</span>{/if}
                <span>{task.runCount} 次</span>
                {#if task.notifyChannels && task.notifyChannels.length > 0}
                  <span>{task.notifyChannels.map(channelShort).join(" / ")}</span>
                {/if}
              </div>
            </div>

            <div class="result">
              <strong
                class:err-text={task.lastStatus === "error" && Boolean(task.lastError)}
                use:tooltip={resultText.length > 26 ? { text: resultText, position: "top" } : null}
              >
                {resultText}
              </strong>
              <small class="num">{formatTime(task.lastRunAt)}</small>
            </div>
          </button>

          {#if view === "active"}
            <div class="row-controls">
              <button
                class="text-button row-run-btn"
                disabled={task.isRunning}
                aria-label={`立即运行 ${task.name}`}
                use:tooltip={"立即运行"}
                on:click={() => run(task)}
              >
                {#if task.isRunning}
                  <Icons name="spinner" size={12} />
                  运行中
                {:else}
                  <Icons name="play" size={12} />
                  运行
                {/if}
              </button>
              {#if task.schedule.kind !== "manual"}
                <button
                  type="button"
                  role="switch"
                  class="toggle"
                  class:on={task.status === "active"}
                  aria-label={`${task.status === "active" ? "暂停" : "启用"}定时：${task.name}`}
                  aria-checked={task.status === "active"}
                  use:tooltip={task.status === "active" ? "暂停定时" : "启用定时"}
                  on:click={() => toggle(task)}
                >
                  <span></span>
                </button>
              {:else}
                <span class="toggle-placeholder" aria-hidden="true"></span>
              {/if}
              <button
                type="button"
                class="icon-button row-more-btn"
                aria-label={`更多操作：${task.name}`}
                use:tooltip={"更多操作"}
                on:click={(e) => openRowMenuFromButton(e, task)}
              >
                <Icons name="more" size={14} />
              </button>
            </div>
          {:else}
            <div class="row-actions">
              <button class="secondary" on:click={() => restore(task)}>恢复</button>
              <button class="text-button danger" on:click={() => (pendingDelete = task)}>删除</button>
            </div>
          {/if}
        </article>
      {/each}
    </section>
  {/if}
</main>

<ContextMenu
  open={ctxOpen}
  x={ctxX}
  y={ctxY}
  items={ctxItems}
  on:close={() => (ctxOpen = false)}
  on:select={(e) => handleContextAction(e.detail)}
/>

{#if message}
  <div
    class="toast-float"
    class:error={messageIsError}
    role={messageIsError ? "alert" : "status"}
    aria-live={messageIsError ? "assertive" : "polite"}
  >
    <span class="toast-icon" aria-hidden="true">
      <Icons name={messageIsError ? "x" : "check"} size={14} />
    </span>
    <span class="toast-text selectable">{message}</span>
    <button class="toast-close" aria-label="关闭提示" on:click={dismissToast}>
      <Icons name="close" size={12} />
    </button>
  </div>
{/if}

{#if dragging}
  <div class="drop-overlay" aria-hidden="true">
    <div class="drop-card">
      <Icons name="upload" size={24} />
      <strong>松开导入任务</strong>
      <span>.sh / .py / 二进制 / .zip</span>
    </div>
  </div>
{/if}

{#if showCreateModal}
  <CreateTaskModal
    initialTab={createModalTab}
    pendingFile={pendingDropFile}
    on:close={closeCreateModal}
    on:created={(e) => onTaskCreated(e.detail)}
  />
{/if}

{#if selected}
  <TaskDrawer
    bind:this={drawerRef}
    task={selected}
    initialTab={drawerInitialTab}
    {settings}
    on:close={() => (selectedId = null)}
    on:updated={async (e) => {
      if (e.detail) setToast(e.detail);
      await refresh(true);
    }}
    on:requestDelete={(e) => (pendingDelete = e.detail)}
    on:openSettings={(e) => openSettings(e.detail)}
  />
{/if}

{#if showSettings && settings}
  <SettingsDialog
    bind:this={settingsRef}
    {settings}
    initialTab={settingsTab}
    on:close={closeSettings}
    on:previewTheme={(e) => applyTheme(e.detail)}
    on:saved={(e) => {
      settings = e.detail;
      applyTheme(e.detail.theme);
    }}
    on:checkUpdate={() => {
      closeSettings();
      openUpdateDialog(true);
    }}
  />
{/if}

{#if showUpdateDialog}
  <UpdateDialog
    initialInfo={updateInfo}
    autoCheck={updateAutoCheck}
    bind:installing={updateInstalling}
    on:checked={(e) => (updateInfo = e.detail)}
    on:close={() => (showUpdateDialog = false)}
  />
{/if}

{#if pendingDelete}
  <div
    class="backdrop modal-center"
    role="presentation"
    on:click={(e) => e.currentTarget === e.target && !deleting && (pendingDelete = null)}
  >
    <div class="dialog compact" role="dialog" aria-modal="true" aria-label="永久删除任务" use:focusTrap>
      <div class="pane-header">
        <h2>永久删除任务</h2>
        <button class="icon-button" aria-label="关闭" disabled={deleting} on:click={() => (pendingDelete = null)}>
          <Icons name="close" size={16} />
        </button>
      </div>
      <div class="pane-body">
        <p class="confirm-copy">
          永久删除「<strong>{pendingDelete.name}</strong>」及其运行日志？此操作不可撤销。
        </p>
      </div>
      <div class="pane-footer">
        <div class="footer-group footer-end">
          <button class="secondary" disabled={deleting} on:click={() => (pendingDelete = null)}>取消</button>
          <button class="danger-button" disabled={deleting} on:click={confirmDelete}>
            {deleting ? "删除中…" : "确认删除"}
          </button>
        </div>
      </div>
    </div>
  </div>
{/if}
