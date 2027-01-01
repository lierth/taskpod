<script lang="ts">
  import { createEventDispatcher, onDestroy, onMount } from "svelte";
  import Icons from "./Icons.svelte";
  import { TaskService, type UpdateInfo, type UpdateProgress } from "./mygo";
  import { focusTrap, formatError, tooltip } from "./ui";

  export let initialInfo: UpdateInfo | null = null;
  export let autoCheck = true;
  export let installing = false;

  const dispatch = createEventDispatcher<{
    close: void;
    checked: UpdateInfo;
  }>();

  let info: UpdateInfo | null = initialInfo;
  let currentVersion = initialInfo?.currentVersion || "";
  let checking = false;
  let errorMsg = "";
  let progress: UpdateProgress = {
    stage: "idle",
    percent: 0,
    downloadedBytes: 0,
    totalBytes: 0,
    message: "",
    error: "",
  };
  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let pollInFlight = false;

  onMount(async () => {
    try {
      currentVersion = await TaskService.getAppVersion();
    } catch {
      // Ignore.
    }
    if (!info && autoCheck) {
      await checkNow();
    }
  });

  onDestroy(() => {
    stopPolling();
  });

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  async function checkNow() {
    checking = true;
    errorMsg = "";
    try {
      info = await TaskService.checkForUpdate();
      currentVersion = info.currentVersion;
      dispatch("checked", info);
    } catch (err) {
      errorMsg = formatError(err);
    } finally {
      checking = false;
    }
  }

  async function startInstall() {
    if (installing) return;
    installing = true;
    errorMsg = "";
    progress = {
      stage: "downloading",
      percent: 0,
      downloadedBytes: 0,
      totalBytes: info?.assetSize || 0,
      message: "正在准备下载…",
      error: "",
    };

    pollTimer = setInterval(async () => {
      if (pollInFlight || document.hidden) return;
      pollInFlight = true;
      try {
        progress = await TaskService.getUpdateProgress();
        if (progress.stage === "error" || progress.stage === "relaunching") {
          stopPolling();
        }
      } catch {
        // Ignore transient poll errors while restarting.
      } finally {
        pollInFlight = false;
      }
    }, 250);

    try {
      await TaskService.downloadAndInstallUpdate();
      progress = await TaskService.getUpdateProgress();
    } catch (err) {
      errorMsg = formatError(err);
      installing = false;
    } finally {
      stopPolling();
    }
  }

  async function openInBrowser() {
    try {
      await TaskService.openExternalURL(info?.releaseUrl || "https://github.com/lierth/taskpod/releases");
    } catch (err) {
      errorMsg = formatError(err);
    }
  }

  function formatBytes(bytes: number) {
    if (!bytes || bytes <= 0) return "";
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  function formatDate(iso: string) {
    if (!iso) return "";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return "";
    return d.toLocaleDateString([], { year: "numeric", month: "numeric", day: "numeric" });
  }
</script>

<div
  class="backdrop modal-center"
  role="presentation"
  on:click={(e) => !installing && e.currentTarget === e.target && dispatch("close")}
>
  <div class="dialog compact" role="dialog" aria-modal="true" aria-label="检查更新" use:focusTrap>
    <div class="pane-header">
      <div class="pane-header-title">
        <h2>检查更新</h2>
      </div>
      <button
        class="icon-button"
        use:tooltip={{ text: "关闭", shortcut: "Esc" }}
        aria-label="关闭"
        disabled={installing}
        on:click={() => dispatch("close")}
      >
        <Icons name="close" size={15} />
      </button>
    </div>

    <div class="pane-body">
      {#if errorMsg}
        <div class="notice error selectable" role="alert">
          <span class="notice-icon"><Icons name="x" size={14} /></span>
          <div class="notice-body">{errorMsg}</div>
        </div>
      {/if}

      {#if checking}
        <div class="notice neutral notice-flush">
          <span class="notice-icon"><Icons name="spinner" size={14} /></span>
          <div class="notice-body">正在检查更新…</div>
        </div>
      {:else if info}
        {#if info.hasUpdate}
          <div class="update-hero">
            <div>
              <div class="update-version num">
                v{info.currentVersion} → <strong>v{info.latestVersion}</strong>
              </div>
              <p class="hint num">
                {#if info.publishedAt}{formatDate(info.publishedAt)}{/if}
                {#if info.assetSize > 0} · {formatBytes(info.assetSize)}{/if}
              </p>
            </div>
            <span class="pill-badge accent">新版本</span>
          </div>

          {#if info.releaseNotes}
            <div class="field release-notes-wrap">
              <span class="field-label">更新内容</span>
              <div class="release-notes selectable">{info.releaseNotes}</div>
            </div>
          {/if}

          {#if installing || progress.stage === "relaunching"}
            <div class="update-progress">
              <div class="record-head">
                <span class="hint">{progress.message || "正在更新…"}</span>
                <span class="record-meta num">
                  {#if progress.stage === "downloading" && progress.totalBytes > 0}
                    {formatBytes(progress.downloadedBytes)} / {formatBytes(progress.totalBytes)} ({progress.percent}%)
                  {:else}
                    {progress.percent}%
                  {/if}
                </span>
              </div>
              <div
                class="progress-track"
                role="progressbar"
                aria-label="更新进度"
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={progress.percent}
              >
                <div class="progress-fill" style="transform: scaleX({Math.max(0, Math.min(100, progress.percent)) / 100});"></div>
              </div>
            </div>
          {/if}
        {:else}
          <div class="notice success notice-flush">
            <span class="notice-icon"><Icons name="check" size={14} /></span>
            <div class="notice-body">
              已是最新版本 <span class="num">v{info.currentVersion}</span>
            </div>
          </div>
        {/if}
      {:else if currentVersion}
        <p class="hint num">当前版本 v{currentVersion}</p>
      {/if}
    </div>

    <div class="pane-footer">
      {#if !info?.hasUpdate || info.canSelfUpdate}
        <button class="text-button" disabled={checking || installing} on:click={openInBrowser}>
          发布页
        </button>
      {:else}
        <span></span>
      {/if}
      <div class="footer-group">
        {#if !info?.hasUpdate}
          <button class="secondary" disabled={checking || installing} on:click={checkNow}>
            <Icons name="refresh" size={13} />
            重新检查
          </button>
        {/if}
        <button class="secondary" disabled={installing} on:click={() => dispatch("close")}>关闭</button>
        {#if info?.hasUpdate && info.canSelfUpdate}
          <button class="primary" disabled={installing} on:click={startInstall}>
            <Icons name="download" size={14} />
            {installing ? "更新中…" : "更新并重启"}
          </button>
        {:else if info?.hasUpdate}
          <button class="primary" on:click={openInBrowser}>前往下载</button>
        {/if}
      </div>
    </div>
  </div>
</div>
