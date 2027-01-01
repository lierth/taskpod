<script lang="ts">
  import { createEventDispatcher, onDestroy, tick } from "svelte";
  import Icons from "../Icons.svelte";
  import { portal } from "../ui";

  export interface ContextMenuItem {
    id: string;
    label?: string;
    icon?:
      | "play"
      | "pause-bars"
      | "code"
      | "file-text"
      | "copy"
      | "archive"
      | "rotate-ccw"
      | "trash"
      | "folder"
      | "download";
    shortcut?: string;
    danger?: boolean;
    disabled?: boolean;
    separator?: boolean;
  }

  export let open = false;
  export let x = 0;
  export let y = 0;
  export let items: ContextMenuItem[] = [];

  const dispatch = createEventDispatcher<{ select: string; close: void }>();

  let menuEl: HTMLDivElement | null = null;
  let posStyle = "";
  let activeIdx = -1;

  $: actionableIndices = items
    .map((it, i) => (!it.separator && !it.disabled ? i : -1))
    .filter((i) => i >= 0);

  $: if (open) {
    setup();
  } else {
    cleanup();
  }

  async function setup() {
    activeIdx = actionableIndices[0] ?? -1;
    const estW = 188;
    const estH = items.reduce((acc, it) => acc + (it.separator ? 9 : 30), 12);
    const left = Math.max(8, Math.min(x, window.innerWidth - estW - 8));
    const top = Math.max(8, Math.min(y, window.innerHeight - estH - 8));
    posStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;min-width:${estW}px;`;
    window.addEventListener("pointerdown", onOutside, true);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    await tick();
    menuEl?.focus({ preventScroll: true });
  }

  function cleanup() {
    window.removeEventListener("pointerdown", onOutside, true);
    window.removeEventListener("scroll", close, true);
    window.removeEventListener("resize", close);
  }

  function onOutside(e: PointerEvent) {
    if (menuEl && e.target instanceof Node && menuEl.contains(e.target)) return;
    close();
  }

  function close() {
    cleanup();
    dispatch("close");
  }

  function pick(it: ContextMenuItem) {
    if (it.disabled || it.separator) return;
    cleanup();
    dispatch("select", it.id);
    dispatch("close");
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close();
    } else if (e.key === "ArrowDown" && actionableIndices.length > 0) {
      e.preventDefault();
      const cur = actionableIndices.indexOf(activeIdx);
      activeIdx = actionableIndices[(cur + 1) % actionableIndices.length] ?? actionableIndices[0];
    } else if (e.key === "ArrowUp" && actionableIndices.length > 0) {
      e.preventDefault();
      const cur = actionableIndices.indexOf(activeIdx);
      activeIdx = actionableIndices[(cur - 1 + actionableIndices.length) % actionableIndices.length] ?? actionableIndices[0];
    } else if (e.key === "Enter" && activeIdx >= 0) {
      e.preventDefault();
      const it = items[activeIdx];
      if (it) pick(it);
    }
  }

  onDestroy(() => cleanup());
</script>

{#if open}
  <div
    bind:this={menuEl}
    use:portal
    class="tp-popover tp-context-menu"
    role="menu"
    tabindex="-1"
    style={posStyle}
    on:keydown={onKey}
    on:contextmenu|preventDefault
  >
    {#each items as item, idx (item.id)}
      {#if item.separator}
        <div class="tp-menu-sep" role="separator"></div>
      {:else}
        <button
          type="button"
          role="menuitem"
          class="tp-menu-item"
          class:active={idx === activeIdx}
          class:danger={item.danger}
          disabled={item.disabled}
          on:mouseenter={() => (activeIdx = idx)}
          on:click={() => pick(item)}
        >
          <span class="tp-menu-icon" aria-hidden="true">
            {#if item.icon}
              <Icons name={item.icon} size={13} />
            {/if}
          </span>
          <span class="tp-menu-label">{item.label}</span>
          {#if item.shortcut}
            <span class="tp-menu-hint num">{item.shortcut}</span>
          {/if}
        </button>
      {/if}
    {/each}
  </div>
{/if}
