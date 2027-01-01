<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import Icons from "../Icons.svelte";

  export let checked = false;
  export let label = "";
  export let disabled = false;
  export let compact = false;

  const dispatch = createEventDispatcher<{ change: boolean }>();

  function toggle() {
    if (disabled) return;
    checked = !checked;
    dispatch("change", checked);
  }
</script>

<button
  type="button"
  role="checkbox"
  aria-checked={checked}
  {disabled}
  class="tp-checkbox"
  class:checked
  class:compact
  on:click={toggle}
>
  <span class="tp-checkbox-box" aria-hidden="true">
    {#if checked}
      <Icons name="check" size={11} />
    {/if}
  </span>
  {#if label}
    <span class="tp-checkbox-label">{label}</span>
  {/if}
</button>
