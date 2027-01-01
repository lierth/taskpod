<script lang="ts">
  import { createEventDispatcher, onDestroy, tick } from "svelte";
  import Icons from "../Icons.svelte";
  import { portal } from "../ui";

  export interface SelectOption {
    value: string;
    label: string;
    hint?: string;
  }

  export let id = "";
  export let value = "";
  export let options: SelectOption[] = [];
  export let disabled = false;
  export let ariaLabel = "";

  const dispatch = createEventDispatcher<{ change: string }>();

  let open = false;
  let triggerEl: HTMLButtonElement | null = null;
  let menuEl: HTMLDivElement | null = null;
  let activeIdx = 0;
  let posStyle = "";
  let openUp = false;

  $: selected = options.find((o) => o.value === value) ?? options[0] ?? null;

  function placeMenu() {
    if (!triggerEl) return;
    const rect = triggerEl.getBoundingClientRect();
    const estHeight = Math.min(260, options.length * 30 + 10);
    const spaceBelow = window.innerHeight - rect.bottom - 12;
    const spaceAbove = rect.top - 12;
    openUp = spaceBelow < estHeight && spaceAbove > spaceBelow;
    const width = Math.max(rect.width, 148);
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    if (openUp) {
      const bottom = window.innerHeight - rect.top + 4;
      posStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;min-width:${Math.round(width)}px;`;
    } else {
      const top = rect.bottom + 4;
      posStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;min-width:${Math.round(width)}px;`;
    }
  }

  async function openMenu() {
    if (disabled || options.length === 0) return;
    activeIdx = Math.max(0, options.findIndex((o) => o.value === value));
    placeMenu();
    open = true;
    window.addEventListener("pointerdown", onDocPointer, true);
    window.addEventListener("scroll", closeMenu, true);
    window.addEventListener("resize", closeMenu);
    await tick();
    menuEl?.focus({ preventScroll: true });
  }

  function closeMenu(refocus = false) {
    if (!open) return;
    open = false;
    cleanupListeners();
    if (refocus) triggerEl?.focus({ preventScroll: true });
  }

  function cleanupListeners() {
    window.removeEventListener("pointerdown", onDocPointer, true);
    window.removeEventListener("scroll", closeMenu, true);
    window.removeEventListener("resize", closeMenu);
  }

  function onDocPointer(e: PointerEvent) {
    const t = e.target as Node | null;
    if (t && (triggerEl?.contains(t) || menuEl?.contains(t))) return;
    closeMenu(false);
  }

  function choose(opt: SelectOption) {
    if (opt.value !== value) {
      value = opt.value;
      dispatch("change", value);
    }
    closeMenu(true);
  }

  function onTriggerKey(e: KeyboardEvent) {
    if (disabled) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      void openMenu();
    }
  }

  function onMenuKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      closeMenu(true);
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      activeIdx = (activeIdx + 1) % options.length;
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      activeIdx = (activeIdx - 1 + options.length) % options.length;
    } else if (e.key === "Home") {
      e.preventDefault();
      activeIdx = 0;
    } else if (e.key === "End") {
      e.preventDefault();
      activeIdx = options.length - 1;
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      const opt = options[activeIdx];
      if (opt) choose(opt);
    } else if (e.key === "Tab") {
      closeMenu(false);
    }
  }

  onDestroy(() => cleanupListeners());
</script>

<button
  bind:this={triggerEl}
  {id}
  type="button"
  class="tp-select-trigger"
  class:open
  {disabled}
  aria-haspopup="listbox"
  aria-expanded={open}
  aria-label={ariaLabel || undefined}
  on:click={() => (open ? closeMenu(false) : openMenu())}
  on:keydown={onTriggerKey}
>
  <span class="tp-select-value">{selected?.label ?? "请选择"}</span>
  <span class="tp-select-chevron" aria-hidden="true">
    <Icons name="chevron-down" size={12} />
  </span>
</button>

{#if open}
  <div
    bind:this={menuEl}
    use:portal
    class="tp-popover tp-select-menu"
    class:open-up={openUp}
    role="listbox"
    tabindex="-1"
    style={posStyle}
    on:keydown={onMenuKey}
  >
    {#each options as opt, idx (opt.value)}
      <button
        type="button"
        role="option"
        aria-selected={opt.value === value}
        class="tp-menu-item"
        class:active={idx === activeIdx}
        class:selected={opt.value === value}
        on:mouseenter={() => (activeIdx = idx)}
        on:click={() => choose(opt)}
      >
        <span class="tp-menu-check" aria-hidden="true">
          {#if opt.value === value}
            <Icons name="check" size={12} />
          {/if}
        </span>
        <span class="tp-menu-label">{opt.label}</span>
        {#if opt.hint}
          <span class="tp-menu-hint">{opt.hint}</span>
        {/if}
      </button>
    {/each}
  </div>
{/if}
