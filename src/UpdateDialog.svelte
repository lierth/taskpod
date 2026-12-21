<script lang="ts">
  import { createEventDispatcher, onDestroy, onMount } from "svelte";
  import Icons from "./Icons.svelte";
  import { TaskService, type UpdateInfo, type UpdateProgress } from "./mygo";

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

  function formatErr(err: unknown): string {
    const raw = err instanceof Error ? err.message : String(err);
    return raw.replace(/^CallError:\s*/i, "").trim();
  }

  async function checkNow() {
    checking = true;
    errorMsg = "";
    try {
      info = await TaskService.checkForUpdate();
      currentVersion = info.currentVersion;
      dispatch("checked", info);
    } catch (err) {
      errorMsg = formatErr(err);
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
      try {
        progress = await TaskService.getUpdateProgress();
        if (progress.stage === "error" || progress.stage === "relaunching") {
          stopPolling();
        }
      } catch {
        // Ignore transient poll errors while restarting.
      }
    }, 200);

    try {
      await TaskService.downloadAndInstallUpdate();
      progress = await TaskService.getUpdateProgress();
    } catch (err) {
      errorMsg = formatErr(err);
      stopPolling();
      installing = false;
    }
  }

  async function openInBrowser() {
    try {
      await TaskService.openExternalURL(info?.releaseUrl || "https://github.com/lierth/taskpod/releases");
    } catch (err) {
      errorMsg = formatErr(err);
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
  <div class="dialog compact" role="dialog" aria-modal="true" aria-label="检查更新">
    <div class="pane-header">
      <div class="pane-header-title">
        <h2>检查更新</h2>
      </div>
      <button
        class="icon-button"
        title="关闭 (Esc)"
        aria-label="关闭"
        disabled={installing}
        on:click={() => dispatch("close")}
      >
        <Icons name="close" size={15} />
      </button>
    </div>

    <div class="pane-body">
      {#if errorMsg}
        <div class="notice error selectable">
          <span class="notice-icon"><Icons name="x" size={14} /></span>
          <div class="notice-body">{errorMsg}</div>
        </div>
      {/if}

      {#if checking}
        <div class="notice neutral" style="margin-bottom: 0;">
          <span class="notice-icon">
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
          </span>
          <div class="notice-body">正在检查最新版本…</div>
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
            <div class="field" style="margin-top: 12px;">
              <span class="field-label">更新内容</span>
              <div class="code-box selectable" style="max-height: 180px;">{info.releaseNotes}</div>
            </div>
          {/if}

          {#if !info.canSelfUpdate}
            <div class="notice warning" style="margin-top: 12px; margin-bottom: 0;">
              <span class="notice-icon"><Icons name="alert" size={14} /></span>
              <div class="notice-body">当前环境不支持一键替换安装，请点击下方按钮前往浏览器下载。</div>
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
              <div class="progress-track">
                <div class="progress-fill" style="width: {progress.percent}%"></div>
              </div>
            </div>
          {/if}
        {:else}
          <div class="notice success" style="margin-bottom: 0;">
            <span class="notice-icon"><Icons name="check" size={14} /></span>
            <div class="notice-body">
              已是最新版本 <span class="num">v{info.currentVersion}</span>
            </div>
          </div>
        {/if}
      {:else}
        <p class="hint num">当前版本 v{currentVersion || "1.1.0"}</p>
      {/if}
    </div>

    <div class="pane-footer">
      <button class="text-button" disabled={checking || installing} on:click={openInBrowser}>
        Releases
      </button>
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
          <button class="primary" on:click={openInBrowser}>浏览器下载</button>
        {/if}
      </div>
    </div>
  </div>
</div>
