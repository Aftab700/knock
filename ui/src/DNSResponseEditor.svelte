<script>
  import Dropdown from './Dropdown.svelte';

  export let dns;
  export let disabled = false;

  function toggleSequence(event) {
    dns.sequence = event.currentTarget.checked
      ? { first_count: 1, second_count: 1, second: { type: dns.type, value: '', ttl: 0, preference: 10 } }
      : undefined;
  }

  $: if (dns.sequence && dns.sequence.second.type !== dns.type) dns.sequence.second.type = dns.type;
</script>

<div class="response-settings">
  <div class="response-grid">
    <label>Record type<Dropdown label="Record type" bind:value={dns.type} {disabled} options={['A', 'AAAA', 'TXT', 'CNAME', 'MX', 'NS', 'NXDOMAIN'].map((type) => ({ value: type, label: type }))} /></label>
    {#if dns.type !== 'NXDOMAIN'}<label>TTL (seconds)<input type="number" min="0" max="4294967295" required bind:value={dns.ttl} {disabled} /></label>{/if}
  </div>
  {#if dns.type !== 'NXDOMAIN'}
    <label>Record value<input placeholder={dns.type === 'TXT' ? 'custom proof text' : 'address or target hostname'} required bind:value={dns.value} {disabled} /></label>
    {#if dns.type === 'MX'}<label>MX preference<input type="number" min="0" max="65535" required bind:value={dns.preference} {disabled} /></label>{/if}
  {/if}
  <label class="checkbox"><input type="checkbox" checked={Boolean(dns.sequence)} on:change={toggleSequence} {disabled} /> Alternate between two responses</label>
  {#if dns.sequence}
    <div class="response-grid">
      <label>First response request count<input type="number" min="1" max="1000000" required bind:value={dns.sequence.first_count} {disabled} /></label>
      <label>Second response request count<input type="number" min="1" max="1000000" required bind:value={dns.sequence.second_count} {disabled} /></label>
    </div>
    {#if dns.type !== 'NXDOMAIN'}
      <label>Second record value<input required bind:value={dns.sequence.second.value} {disabled} /></label>
      <label>Second TTL (seconds)<input type="number" min="0" max="4294967295" required bind:value={dns.sequence.second.ttl} {disabled} /></label>
      {#if dns.type === 'MX'}<label>Second MX preference<input type="number" min="0" max="65535" required bind:value={dns.sequence.second.preference} {disabled} /></label>{/if}
    {/if}
    <p class="hint">Counts all matching requests for this rule, then repeats. Changing the response restarts the sequence. DNS caches can delay seeing a new answer; use a low TTL when needed.</p>
  {/if}
  <p class="hint">The record is returned for matching DNS query types. Active ACME challenge TXT records take precedence.</p>
</div>
