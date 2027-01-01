<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import Icons from "../Icons.svelte";

  export let id = "";
  export let value = 0;
  export let min = 0;
  export let max = Number.MAX_SAFE_INTEGER;
  export let step = 1;
  export let unit = "";
  export let disabled = false;
  export let ariaLabel = "";

  const dispatch = createEventDispatcher<{ change: number }>();

  let text = String(value ?? 0);
  let focused = false;

  $: if (!focused) {
    text = String(value ?? 0);
  }

  function clamp(n: number): number {
    if (!Number.isFinite(n)) return Math.max(min, 0);
    return Math.min(max, Math.max(min, Math.round(n)));
  }

  function commit(next: number) {
    const clamped = clamp(next);
    value = clamped;
    text = String(clamped);
    dispatch("change", clamped);
  }

  function bump(delta: number) {
    if (disabled) return;
    commit((Number(value) || 0) + delta);
  }

  function onInput(e: Event) {
    const raw = (e.currentTarget as HTMLInputElement).value.replace(/[^\d-]/g, "");
    text = raw;
    if (raw !== "" && raw !== "-") {
      const parsed = Number(raw);
      if (Number.isFinite(parsed)) {
        value = clamp(parsed);
        dispatch("change", value);
      }
    }
  }

  function onBlur() {
    focused = false;
    const parsed = Number(text);
    commit(text.trim() === "" || Number.isNaN(parsed) ? value : parsed);
  }

  function onKeyDown(e: KeyboardEvent) {
    const mult = e.shiftKey ? 10 : 1;
    if (e.key === "ArrowUp") {
      e.preventDefault();
      bump(step * mult);
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      bump(-step * mult);
    }
  }
</script>

<div class="tp-stepper" class:focused class:disabled>
  <input
    {id}
    type="text"
    inputmode="numeric"
    class="tp-stepper-input num"
    {disabled}
    aria-label={ariaLabel || undefined}
    value={text}
    on:focus={() => (focused = true)}
    on:blur={onBlur}
    on:input={onInput}
    on:keydown={onKeyDown}
  />
  {#if unit}
    <span class="tp-stepper-unit" aria-hidden="true">{unit}</span>
  {/if}
  <div class="tp-stepper-btns">
    <button
      type="button"
      class="tp-stepper-btn"
      tabindex="-1"
      aria-label="减少"
      disabled={disabled || value <= min}
      on:click={() => bump(-step)}
    >
      <Icons name="minus" size={11} />
    </button>
    <button
      type="button"
      class="tp-stepper-btn"
      tabindex="-1"
      aria-label="增加"
      disabled={disabled || value >= max}
      on:click={() => bump(step)}
    >
      <Icons name="plus" size={11} />
    </button>
  </div>
</div>
