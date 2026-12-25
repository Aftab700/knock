<script>
  import { onDestroy } from 'svelte';
  import { copyToClipboard } from './clipboard.js';

  export let value;
  export let label;
  export let feedback = 'Copied';
  export let iconOnly = false;
  export let disabled = false;

  let state = '';
  let message = '';
  let resetTimer;
  let previousValue = value;
  let generation = 0;

  $: if (value !== previousValue) {
    previousValue = value;
    generation++;
    clearTimeout(resetTimer);
    state = '';
    message = '';
  }

  onDestroy(() => clearTimeout(resetTimer));

  async function copy() {
    clearTimeout(resetTimer);
    state = '';
    message = '';
    const current = ++generation;
    try {
      await copyToClipboard(value);
      if (current !== generation) return;
      state = 'copied';
      message = feedback;
    } catch (cause) {
      if (current !== generation) return;
      state = 'error';
      message = cause.message;
    }
    resetTimer = setTimeout(() => { state = ''; message = ''; }, state === 'copied' ? 900 : 2500);
  }
</script>

<span class="copy-control">
  <button type="button" class:icon-only={iconOnly} class:copy-success={state === 'copied'} class:copy-error={state === 'error'} aria-label={label} title={label} {disabled} on:click={copy}>
    {#if iconOnly}<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8" y="8" width="12" height="13" rx="2"/><path d="M16 8V5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h3"/></svg>{:else}{label}{/if}
  </button>
  {#if state}<span class:error={state === 'error'} class:copy-feedback-success={state === 'copied'} class="copy-tooltip" role={state === 'error' ? 'alert' : 'status'}>{message}</span>{/if}
</span>
