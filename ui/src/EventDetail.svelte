<script>
  import CopyButton from './CopyButton.svelte';
  import PayloadEditor from './PayloadEditor.svelte';
  import { formatTimestamp } from './time.js';
  import { displayPayload } from './payload.js';

  export let event;
  export let rawText;
  export let timeZone;

  $: responseText = displayPayload(event.response_raw) || 'Response was not recorded for this interaction.';
</script>

<div class="event-detail-layout">
  <dl class="detail-grid event-metadata">
    <div><dt>Client address</dt><dd class="mono">{event.remote_addr}</dd></div>
    <div><dt>Protocol</dt><dd>{event.protocol.toUpperCase()}</dd></div>
    <div><dt>Timestamp</dt><dd><time datetime={event.created_at}>{formatTimestamp(event.created_at, event.time_zone_abbr, timeZone)}</time></dd></div>
    <div><dt>Host</dt><dd class="mono">{event.host}</dd></div>
    <div><dt>Port</dt><dd>{event.port}</dd></div>
    <div><dt>Matched rules</dt><dd>{event.matched_rules?.join(', ') || 'None'}</dd></div>
  </dl>
  <div class="event-detail-payloads">
    <div class="section-head payload-heading"><h3>{event.protocol === 'http' ? 'Raw request' : 'Captured input'}</h3><CopyButton value={rawText} label="Copy captured input" feedback="Input copied" iconOnly /></div>
    <PayloadEditor text={displayPayload(rawText)} label={event.protocol === 'http' ? 'Raw request' : 'Captured input'} />
    <div class="section-head payload-heading"><h3>Response sent</h3></div>
    <PayloadEditor text={responseText} label="Response sent" />
  </div>
</div>
