<script lang="ts">
  import { createEventDispatcher, onDestroy } from "svelte";
  import Icons from "./Icons.svelte";
  import NumberStepper from "./components/NumberStepper.svelte";
  import { TaskService, type Task } from "./mygo";
  import { focusTrap, formatError, handleEditorTab } from "./ui";

  export let initialTab: "script" | "import" | "binary" = "script";
  export let pendingFile: File | null = null;

  const webMode = typeof window !== "undefined" && window.__TASKPOD_WEB__ === true;

  const dispatch = createEventDispatcher<{
    close: void;
    created: Task;
  }>();

  const SHELL_STARTER = `#!/bin/zsh
set -euo pipefail

echo "TaskPod shell task finished at $(date '+%H:%M:%S')"
`;

  const PYTHON_STARTER = `#!/usr/bin/env python3
from datetime import datetime

print(f"TaskPod python task finished at {datetime.now().strftime('%H:%M:%S')}")
`;

  let tab: "script" | "import" | "binary" = pendingFile ? "import" : initialTab;
  let busy = false;
  let errorMsg = "";

  let name = "";
  let runtime: "shell" | "python" = "shell";
  let scriptContent = SHELL_STARTER;
  let scheduleKind: "interval" | "cron" | "manual" = "cron";
  let everySeconds = 300;
  let cronExpr = "0 9 * * *";

  let binName = "";
  let binaryPath = "";
  let binArgsText = "";
  let binScheduleKind: "interval" | "cron" | "manual" = "manual";
  let binEverySeconds = 300;
  let binCronExpr = "0 9 * * *";

  let cronPreviews: string[] = [];
  let cronError = "";
  let cronTimer: ReturnType<typeof setTimeout> | null = null;
  let cronSeq = 0;

  let fileInput: HTMLInputElement | null = null;

  $: if (pendingFile) {
    tab = "import";
  }

  $: activeCron =
    tab === "script" && scheduleKind === "cron"
      ? cronExpr
      : tab === "binary" && binScheduleKind === "cron"
        ? binCronExpr
        : null;

  $: if (activeCron !== null) {
    scheduleCronPreview(activeCron);
  } else {
    if (cronTimer) clearTimeout(cronTimer);
    cronPreviews = [];
    cronError = "";
  }

  onDestroy(() => {
    if (cronTimer) clearTimeout(cronTimer);
  });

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
        const res = await TaskService.previewCron(trimmed, 2);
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

  function switchRuntime(next: "shell" | "python") {
    if (runtime === next) return;
    const isDefault = scriptContent === SHELL_STARTER || scriptContent === PYTHON_STARTER || scriptContent.trim() === "";
    runtime = next;
    if (isDefault) {
      scriptContent = next === "python" ? PYTHON_STARTER : SHELL_STARTER;
    }
  }

  function parseArgsLine(raw: string): string[] {
    const matches = raw.match(/(?:[^\s"']+|"[^"]*"|'[^']*')+/g);
    if (!matches) return [];
    return matches.map((s) => s.replace(/^["']|["']$/g, ""));
  }

  function deriveNameFromPath(path: string): string {
    const base = path.trim().split(/[/\\]/).pop() || "";
    return base.replace(/\.[^.]+$/, "") || base;
  }

  function toBase64(bytes: Uint8Array): string {
    let binary = "";
    const chunk = 0x8000;
    for (let i = 0; i < bytes.length; i += chunk) {
      binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
    }
    return btoa(binary);
  }

  async function createScript() {
    if (cronError) return;
    busy = true;
    errorMsg = "";
    try {
      const task = await TaskService.createTask({
        name: name.trim(),
        description: "",
        runtime,
        interpreter: "",
        scriptContent,
        binaryPath: "",
        args: [],
        workingDir: "",
        outputMode: "auto",
        scheduleKind,
        everySeconds: Math.max(1, Number(everySeconds) || 300),
        cronExpr: cronExpr.trim(),
        startAt: "",
      });
      dispatch("created", task);
    } catch (err) {
      errorMsg = formatError(err);
    } finally {
      busy = false;
    }
  }

  async function pickBinary() {
    errorMsg = "";
    try {
      const picked = await TaskService.pickLocalFile();
      if (picked) {
        binaryPath = picked;
        if (!binName.trim()) {
          binName = deriveNameFromPath(picked);
        }
      }
    } catch (err) {
      errorMsg = formatError(err);
    }
  }

  async function createBinaryTask() {
    if (cronError) return;
    busy = true;
    errorMsg = "";
    try {
      const trimmedPath = binaryPath.trim();
      const task = await TaskService.createTask({
        name: binName.trim() || deriveNameFromPath(trimmedPath),
        description: "",
        runtime: "binary",
        interpreter: "",
        scriptContent: "",
        binaryPath: trimmedPath,
        args: parseArgsLine(binArgsText),
        workingDir: "",
        outputMode: "auto",
        scheduleKind: binScheduleKind,
        everySeconds: Math.max(1, Number(binEverySeconds) || 300),
        cronExpr: binCronExpr.trim(),
        startAt: "",
      });
      dispatch("created", task);
    } catch (err) {
      errorMsg = formatError(err);
    } finally {
      busy = false;
    }
  }

  async function importFile(file: File) {
    busy = true;
    errorMsg = "";
    try {
      const bytes = new Uint8Array(await file.arrayBuffer());
      const task = await TaskService.importTaskFile(file.name, toBase64(bytes));
      dispatch("created", task);
    } catch (err) {
      errorMsg = formatError(err);
    } finally {
      busy = false;
    }
  }

  async function onFileChange(e: { currentTarget: HTMLInputElement }) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = "";
    if (!file) return;
    await importFile(file);
  }

  async function importDir() {
    busy = true;
    errorMsg = "";
    try {
      const task = await TaskService.pickAndImportDirectory();
      if (task?.id) {
        dispatch("created", task);
      }
    } catch (err) {
      errorMsg = formatError(err);
    } finally {
      busy = false;
    }
  }
</script>

<div
  class="backdrop modal-center"
  role="presentation"
  on:click={(e) => e.currentTarget === e.target && !busy && dispatch("close")}
>
  <div class="dialog create-modal" role="dialog" aria-modal="true" aria-label="新建任务" use:focusTrap>
    <div class="pane-header">
      <h2>新建任务</h2>
      <button class="icon-button" aria-label="关闭" disabled={busy} on:click={() => dispatch("close")}>
        <Icons name="close" size={16} />
      </button>
    </div>

    <div class="modal-tabs" role="tablist">
      <button type="button" role="tab" aria-selected={tab === "script"} on:click={() => { tab = "script"; errorMsg = ""; }}>
        <Icons name="code" size={14} />
        新建脚本
      </button>
      <button type="button" role="tab" aria-selected={tab === "import"} on:click={() => { tab = "import"; errorMsg = ""; }}>
        <Icons name="upload" size={14} />
        导入文件
      </button>
      <button type="button" role="tab" aria-selected={tab === "binary"} on:click={() => { tab = "binary"; errorMsg = ""; }}>
        <Icons name="terminal" size={14} />
        关联程序
      </button>
    </div>

    <div class="pane-body">
      {#if errorMsg}
        <div class="notice error selectable" role="alert">
          <span class="notice-icon"><Icons name="x" size={14} /></span>
          <div class="notice-body">{errorMsg}</div>
        </div>
      {/if}

      {#if tab === "script"}
        <div class="field-row">
          <div class="field">
            <label for="new-name">名称</label>
            <input id="new-name" type="text" bind:value={name} placeholder="例如：每日数据备份" />
          </div>
          <div class="field">
            <span class="field-label">语言</span>
            <div class="seg full" role="radiogroup" aria-label="脚本语言">
              <button type="button" role="radio" aria-checked={runtime === "shell"} class:active={runtime === "shell"} on:click={() => switchRuntime("shell")}>Shell</button>
              <button type="button" role="radio" aria-checked={runtime === "python"} class:active={runtime === "python"} on:click={() => switchRuntime("python")}>Python</button>
            </div>
          </div>
        </div>

        <div class="field-row">
          <div class="field">
            <span class="field-label">计划</span>
            <div class="seg full" role="radiogroup" aria-label="计划方式">
              <button type="button" role="radio" aria-checked={scheduleKind === "cron"} class:active={scheduleKind === "cron"} on:click={() => (scheduleKind = "cron")}>Cron</button>
              <button type="button" role="radio" aria-checked={scheduleKind === "interval"} class:active={scheduleKind === "interval"} on:click={() => (scheduleKind = "interval")}>间隔</button>
              <button type="button" role="radio" aria-checked={scheduleKind === "manual"} class:active={scheduleKind === "manual"} on:click={() => (scheduleKind = "manual")}>手动</button>
            </div>
          </div>
          {#if scheduleKind === "cron"}
            <div class="field">
              <label for="new-cron">Cron（分 时 日 月 周）</label>
              <input
                id="new-cron"
                type="text"
                class="mono"
                class:invalid={Boolean(cronError)}
                aria-invalid={Boolean(cronError)}
                bind:value={cronExpr}
                placeholder="0 9 * * *"
              />
              {#if cronError}
                <p class="hint err-text">{cronError}</p>
              {:else if cronPreviews.length > 0}
                <div class="cron-preview">
                  {#each cronPreviews as ts}
                    <span class="cron-preview-pill">{ts}</span>
                  {/each}
                </div>
              {/if}
            </div>
          {:else if scheduleKind === "interval"}
            <div class="field">
              <label for="new-every">间隔</label>
              <NumberStepper id="new-every" bind:value={everySeconds} min={1} step={10} unit="秒" />
            </div>
          {/if}
        </div>

        <div class="field">
          <label for="new-code">脚本内容</label>
          <textarea
            id="new-code"
            class="script-editor mono"
            rows="10"
            spellcheck="false"
            bind:value={scriptContent}
            on:keydown={(e) => handleEditorTab(e, () => scriptContent, (v) => (scriptContent = v))}
          ></textarea>
        </div>
      {:else if tab === "import"}
        {#if pendingFile}
          <div class="drop-file-chip">
            <div class="drop-file-info">
              <Icons name="file-text" size={14} />
              <span class="mono">{pendingFile.name}</span>
            </div>
            <button type="button" class="text-button" disabled={busy} on:click={() => (pendingFile = null)}>更换</button>
          </div>
        {:else}
          <div class="dropzone-box">
            <span class="dropzone-icon" aria-hidden="true">
              <Icons name="upload" size={16} />
            </span>
            <p class="hint">拖入或选择 .sh / .py / 可执行程序 / .zip 任务包</p>
            <div class="import-actions" style="margin-top: 2px;">
              <button class="primary" disabled={busy} on:click={() => fileInput?.click()}>
                <Icons name="upload" size={14} />
                选择文件
              </button>
              {#if !webMode}
                <button class="secondary" disabled={busy} on:click={importDir}>
                  <Icons name="folder" size={14} />
                  选择目录
                </button>
              {/if}
            </div>
          </div>
        {/if}

        <input
          bind:this={fileInput}
          type="file"
          class="hidden-input"
          on:change={onFileChange}
        />
      {:else}
        <div class="field">
          <label for="bin-path">程序路径</label>
          <div class="path-picker">
            <input id="bin-path" type="text" class="mono" bind:value={binaryPath} placeholder="/usr/local/bin/rclone" />
            {#if !webMode}
              <button type="button" class="secondary" on:click={pickBinary}>浏览…</button>
            {/if}
          </div>
        </div>
        <div class="field-row">
          <div class="field">
            <label for="bin-name">名称</label>
            <input id="bin-name" type="text" bind:value={binName} placeholder="默认取文件名" />
          </div>
          <div class="field">
            <label for="bin-args">启动参数</label>
            <input id="bin-args" type="text" class="mono" bind:value={binArgsText} placeholder="sync /src remote:dst" />
          </div>
        </div>
        <div class="field-row">
          <div class="field">
            <span class="field-label">计划</span>
            <div class="seg full" role="radiogroup" aria-label="计划方式">
              <button type="button" role="radio" aria-checked={binScheduleKind === "cron"} class:active={binScheduleKind === "cron"} on:click={() => (binScheduleKind = "cron")}>Cron</button>
              <button type="button" role="radio" aria-checked={binScheduleKind === "interval"} class:active={binScheduleKind === "interval"} on:click={() => (binScheduleKind = "interval")}>间隔</button>
              <button type="button" role="radio" aria-checked={binScheduleKind === "manual"} class:active={binScheduleKind === "manual"} on:click={() => (binScheduleKind = "manual")}>手动</button>
            </div>
          </div>
          {#if binScheduleKind === "cron"}
            <div class="field">
              <label for="bin-cron">Cron（分 时 日 月 周）</label>
              <input
                id="bin-cron"
                type="text"
                class="mono"
                class:invalid={Boolean(cronError)}
                aria-invalid={Boolean(cronError)}
                bind:value={binCronExpr}
                placeholder="0 9 * * *"
              />
              {#if cronError}
                <p class="hint err-text">{cronError}</p>
              {:else if cronPreviews.length > 0}
                <div class="cron-preview">
                  {#each cronPreviews as ts}
                    <span class="cron-preview-pill">{ts}</span>
                  {/each}
                </div>
              {/if}
            </div>
          {:else if binScheduleKind === "interval"}
            <div class="field">
              <label for="bin-every">间隔</label>
              <NumberStepper id="bin-every" bind:value={binEverySeconds} min={1} step={10} unit="秒" />
            </div>
          {/if}
        </div>
      {/if}
    </div>

    <div class="pane-footer">
      <div class="footer-group footer-end">
        <button class="secondary" disabled={busy} on:click={() => dispatch("close")}>取消</button>
        {#if tab === "script"}
          <button class="primary" disabled={busy || !name.trim() || !scriptContent.trim() || Boolean(cronError)} on:click={createScript}>
            {busy ? "创建中…" : "创建"}
          </button>
        {:else if tab === "import" && pendingFile}
          <button class="primary" disabled={busy} on:click={() => pendingFile && importFile(pendingFile)}>
            {busy ? "导入中…" : "确认导入"}
          </button>
        {:else if tab === "binary"}
          <button class="primary" disabled={busy || !binaryPath.trim() || Boolean(cronError)} on:click={createBinaryTask}>
            {busy ? "创建中…" : "创建"}
          </button>
        {/if}
      </div>
    </div>
  </div>
</div>
