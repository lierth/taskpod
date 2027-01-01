<script lang="ts">
  import { createEventDispatcher, onDestroy } from "svelte";
  import Icons from "../Icons.svelte";
  import { portal } from "../ui";
  import NumberStepper from "./NumberStepper.svelte";

  export let id = "";
  export let value = ""; // "YYYY-MM-DDTHH:mm"
  export let placeholder = "选择执行时间";

  const dispatch = createEventDispatcher<{ change: string }>();

  const WEEKDAYS = ["一", "二", "三", "四", "五", "六", "日"];

  let open = false;
  let triggerEl: HTMLButtonElement | null = null;
  let popEl: HTMLDivElement | null = null;
  let posStyle = "";

  let viewYear = new Date().getFullYear();
  let viewMonth = new Date().getMonth(); // 0-11
  let selYear = viewYear;
  let selMonth = viewMonth;
  let selDay = new Date().getDate();
  let selHour = 9;
  let selMinute = 0;

  const pad = (n: number) => String(n).padStart(2, "0");

  function parseFromValue(val: string) {
    const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(val || "");
    if (m) {
      selYear = Number(m[1]);
      selMonth = Number(m[2]) - 1;
      selDay = Number(m[3]);
      selHour = Number(m[4]);
      selMinute = Number(m[5]);
      viewYear = selYear;
      viewMonth = selMonth;
    } else {
      const d = new Date(Date.now() + 10 * 60 * 1000);
      selYear = d.getFullYear();
      selMonth = d.getMonth();
      selDay = d.getDate();
      selHour = d.getHours();
      selMinute = d.getMinutes();
      viewYear = selYear;
      viewMonth = selMonth;
    }
  }

  function emitCurrent() {
    const next = `${selYear}-${pad(selMonth + 1)}-${pad(selDay)}T${pad(selHour)}:${pad(selMinute)}`;
    value = next;
    dispatch("change", next);
  }

  $: displayLabel = value ? value.replace("T", " ") : "";

  $: monthCells = (() => {
    const first = new Date(viewYear, viewMonth, 1);
    const startOffset = (first.getDay() + 6) % 7; // Monday = 0
    const daysCount = new Date(viewYear, viewMonth + 1, 0).getDate();
    const cells: (number | null)[] = [];
    for (let i = 0; i < startOffset; i++) cells.push(null);
    for (let d = 1; d <= daysCount; d++) cells.push(d);
    return cells;
  })();

  function placePopover() {
    if (!triggerEl) return;
    const rect = triggerEl.getBoundingClientRect();
    const width = 276;
    const estHeight = 320;
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    if (window.innerHeight - rect.bottom < estHeight && rect.top > estHeight) {
      posStyle = `left:${Math.round(left)}px;bottom:${Math.round(window.innerHeight - rect.top + 4)}px;width:${width}px;`;
    } else {
      posStyle = `left:${Math.round(left)}px;top:${Math.round(rect.bottom + 4)}px;width:${width}px;`;
    }
  }

  function openPop() {
    parseFromValue(value);
    placePopover();
    open = true;
    window.addEventListener("pointerdown", onDocPointer, true);
    window.addEventListener("keydown", onKey, true);
  }

  function closePop() {
    if (!open) return;
    open = false;
    cleanup();
  }

  function cleanup() {
    window.removeEventListener("pointerdown", onDocPointer, true);
    window.removeEventListener("keydown", onKey, true);
  }

  function onDocPointer(e: PointerEvent) {
    const t = e.target as Node | null;
    if (t && (triggerEl?.contains(t) || popEl?.contains(t))) return;
    closePop();
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      closePop();
      triggerEl?.focus({ preventScroll: true });
    }
  }

  function shiftMonth(delta: number) {
    const d = new Date(viewYear, viewMonth + delta, 1);
    viewYear = d.getFullYear();
    viewMonth = d.getMonth();
  }

  function pickDay(day: number) {
    selYear = viewYear;
    selMonth = viewMonth;
    selDay = day;
    emitCurrent();
  }

  function applyPreset(kind: "10m" | "1h" | "tomorrow9") {
    let d: Date;
    if (kind === "10m") {
      d = new Date(Date.now() + 10 * 60 * 1000);
    } else if (kind === "1h") {
      d = new Date(Date.now() + 60 * 60 * 1000);
    } else {
      d = new Date();
      d.setDate(d.getDate() + 1);
      d.setHours(9, 0, 0, 0);
    }
    selYear = d.getFullYear();
    selMonth = d.getMonth();
    selDay = d.getDate();
    selHour = d.getHours();
    selMinute = d.getMinutes();
    viewYear = selYear;
    viewMonth = selMonth;
    emitCurrent();
  }

  function clearValue(e: MouseEvent) {
    e.stopPropagation();
    value = "";
    dispatch("change", "");
  }

  onDestroy(() => cleanup());
</script>

<div class="tp-dt-wrap">
  <button
    bind:this={triggerEl}
    {id}
    type="button"
    class="tp-select-trigger tp-dt-trigger"
    class:open
    aria-haspopup="dialog"
    aria-expanded={open}
    on:click={() => (open ? closePop() : openPop())}
  >
    <span class="tp-dt-left">
      <Icons name="calendar" size={13} />
      <span class:tp-dt-placeholder={!displayLabel} class="num">
        {displayLabel || placeholder}
      </span>
    </span>
    {#if displayLabel}
      <span
        role="button"
        tabindex="-1"
        class="tp-dt-clear"
        aria-label="清空时间"
        on:click={clearValue}
        on:keydown={() => {}}
      >
        <Icons name="close" size={11} />
      </span>
    {:else}
      <span class="tp-select-chevron" aria-hidden="true">
        <Icons name="chevron-down" size={12} />
      </span>
    {/if}
  </button>

  {#if open}
    <div bind:this={popEl} use:portal class="tp-popover tp-dt-popover" style={posStyle} role="dialog" aria-label="选择日期和时间">
      <div class="tp-dt-presets">
        <button type="button" class="preset-chip" on:click={() => applyPreset("10m")}>10 分钟后</button>
        <button type="button" class="preset-chip" on:click={() => applyPreset("1h")}>1 小时后</button>
        <button type="button" class="preset-chip" on:click={() => applyPreset("tomorrow9")}>明天 09:00</button>
      </div>

      <div class="tp-dt-month-bar">
        <button type="button" class="icon-button" aria-label="上个月" on:click={() => shiftMonth(-1)}>
          <Icons name="chevron-left" size={13} />
        </button>
        <span class="tp-dt-month-title num">{viewYear} 年 {viewMonth + 1} 月</span>
        <button type="button" class="icon-button" aria-label="下个月" on:click={() => shiftMonth(1)}>
          <Icons name="chevron-right" size={13} />
        </button>
      </div>

      <div class="tp-dt-grid tp-dt-weekdays">
        {#each WEEKDAYS as wd}
          <span>{wd}</span>
        {/each}
      </div>

      <div class="tp-dt-grid">
        {#each monthCells as day}
          {#if day === null}
            <span></span>
          {:else}
            {@const isSel = viewYear === selYear && viewMonth === selMonth && day === selDay}
            <button
              type="button"
              class="tp-dt-day num"
              class:selected={isSel}
              on:click={() => pickDay(day)}
            >
              {day}
            </button>
          {/if}
        {/each}
      </div>

      <div class="tp-dt-time-row">
        <span class="hint">时间</span>
        <div class="tp-dt-time-inputs">
          <NumberStepper
            bind:value={selHour}
            min={0}
            max={23}
            unit="时"
            ariaLabel="小时"
            on:change={emitCurrent}
          />
          <NumberStepper
            bind:value={selMinute}
            min={0}
            max={59}
            unit="分"
            ariaLabel="分钟"
            on:change={emitCurrent}
          />
        </div>
      </div>
    </div>
  {/if}
</div>
