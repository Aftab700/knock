<script>
  import { createEventDispatcher, tick } from 'svelte';

  export let value = '';
  export let options = [];
  export let label = '';
  export let disabled = false;
  export let compact = false;

  const dispatch = createEventDispatcher();
  const id = `dropdown-${Math.random().toString(36).slice(2)}`;
  let trigger;
  let menu;
  let open = false;

  $: selectedIndex = options.findIndex((option) => option.value === value);
  $: selectedLabel = options[selectedIndex]?.label ?? options[0]?.label ?? '';

  function portal(node) {
    const host = trigger?.closest('dialog[open]') || document.body;
    host.appendChild(node);
    return { destroy() { node.remove(); } };
  }

  function positionMenu() {
    if (!trigger || !menu) return;
    const rect = trigger.getBoundingClientRect();
    const width = Math.max(rect.width, 150);
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    const spaceBelow = window.innerHeight - rect.bottom - 8;
    const spaceAbove = rect.top - 8;
    const above = spaceBelow < 180 && spaceAbove > spaceBelow;
    menu.style.left = `${left}px`;
    menu.style.width = `${Math.min(width, window.innerWidth - 16)}px`;
    menu.style.maxHeight = `${Math.max(80, Math.min(240, above ? spaceAbove : spaceBelow))}px`;
    menu.style.top = above ? '' : `${rect.bottom + 4}px`;
    menu.style.bottom = above ? `${window.innerHeight - rect.top + 4}px` : '';
  }

  function close(focusTrigger = false) {
    if (!open) return;
    open = false;
    if (focusTrigger) trigger?.focus();
  }

  async function show(focusIndex = -1) {
    if (disabled || !options.length) return;
    open = true;
    await tick();
    positionMenu();
    if (focusIndex >= 0) menu?.querySelectorAll('[role="option"]')[focusIndex]?.focus();
  }

  async function choose(option) {
    if (option.value !== value) {
      value = option.value;
      close(true);
      await tick();
      dispatch('change', { value });
      return;
    }
    close(true);
  }

  function onTriggerKeydown(event) {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      show(event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1 : Math.max(selectedIndex, 0));
    } else if (event.key === 'Escape') close();
  }

  function onOptionKeydown(event, index) {
    let next = index;
    if (event.key === 'ArrowDown') next = Math.min(index + 1, options.length - 1);
    else if (event.key === 'ArrowUp') next = Math.max(index - 1, 0);
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = options.length - 1;
    else if (event.key === 'Escape' || event.key === 'Tab') { close(event.key === 'Escape'); return; }
    else return;
    event.preventDefault();
    menu?.querySelectorAll('[role="option"]')[next]?.focus();
  }

  function onPointerDown(event) {
    if (!trigger?.contains(event.target) && !menu?.contains(event.target)) close();
  }

  function onFocusIn(event) {
    if (!trigger?.contains(event.target) && !menu?.contains(event.target)) close();
  }

  function onScroll(event) {
    if (!menu?.contains(event.target)) close();
  }

</script>

<svelte:window on:pointerdown={onPointerDown} on:focusin={onFocusIn} on:scroll|capture={onScroll} on:resize={() => close()} />

<button bind:this={trigger} type="button" class="app-dropdown-trigger" class:compact aria-label={label} aria-haspopup="listbox" aria-expanded={open} aria-controls={open ? id : undefined} {disabled} on:click={() => open ? close() : show()} on:keydown={onTriggerKeydown}>
  <span class="app-dropdown-value">{selectedLabel}</span><span class="app-dropdown-chevron" aria-hidden="true">⌄</span>
</button>
{#if open}
  <div bind:this={menu} use:portal class="app-dropdown-menu" id={id} role="listbox" aria-label={label}>
    {#each options as option, index (option.value)}
      <button type="button" role="option" aria-selected={option.value === value} class:selected={option.value === value} on:click={() => choose(option)} on:keydown={(event) => onOptionKeydown(event, index)}>{option.label}</button>
    {/each}
  </div>
{/if}
