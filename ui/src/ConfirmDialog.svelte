<script>
  import { onDestroy } from 'svelte';

  let dialog;
  let cancelButton;
  let title = '';
  let warning = '';
  let action = '';
  let resolvePending;

  export function ask(nextTitle, nextWarning, nextAction) {
    if (dialog.open) return Promise.resolve(false);
    title = nextTitle;
    warning = nextWarning;
    action = nextAction;
    return new Promise((resolve) => {
      resolvePending = resolve;
      dialog.showModal();
      cancelButton.focus();
    });
  }

  function finish(confirmed) {
    const resolve = resolvePending;
    resolvePending = undefined;
    if (dialog.open) dialog.close();
    resolve?.(confirmed);
  }

  onDestroy(() => finish(false));
</script>

<dialog bind:this={dialog} class="form-dialog confirm-dialog" role="alertdialog" aria-labelledby="confirm-dialog-title" aria-describedby="confirm-dialog-warning" on:close={() => finish(false)}>
  <h2 id="confirm-dialog-title">{title}</h2>
  <p id="confirm-dialog-warning" class="confirm-warning">{warning}</p>
  <div class="form-actions">
    <button type="button" bind:this={cancelButton} on:click={() => finish(false)}>Cancel</button>
    <button type="button" class="danger-button" on:click={() => finish(true)}>{action}</button>
  </div>
</dialog>
