<script>
  import { onMount } from 'svelte';

  export let text;
  export let label;
  let host;
  let editor;

  onMount(() => {
    let alive = true;
    import('./payloadEditor.js').then(({ createPayloadEditor }) => {
      if (alive) editor = createPayloadEditor(host, text, label);
    }).catch((cause) => { if (alive) console.error('Could not load the payload editor', cause); });
    return () => { alive = false; editor?.destroy(); };
  });

  $: if (editor && editor.state.doc.toString() !== text) {
    editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: text }, selection: { anchor: 0 } });
  }
</script>

<div class="editor payload-editor" bind:this={host}>
  {#if !editor}<pre class="payload-fallback">{text}</pre>{/if}
</div>
