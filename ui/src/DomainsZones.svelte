<script>
  import { request } from './api.js';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import Dropdown from './Dropdown.svelte';
  import { generateZoneName } from './random.js';

  export let isAdministrator = false;
  export let zones;
  export let domains;
  export let onZonesChanged;
  export let onOpenZone;

  let zoneName = '';
  let zoneNameLength = 10;
  let domainName = '';
  let createDomainDialog;
  let createZoneDialog;
  let retentionDialog;
  let retentionZone;
  let maxAgeDays = 0;
  let maxCount = 0;
  let retentionError = '';
  let confirmDialog;
  let domainInput;
  let zoneInput;
  let zoneSearch = '';
  let domainFilter = '';
  let selectedDomain = '';
  let error = '';
  let creationError = '';
  let notice = '';
  let busy = false;
  const zoneLabelPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i;
  $: if (domains.length && !domains.includes(selectedDomain)) selectedDomain = domains[0];
  $: if (domainFilter && !domains.includes(domainFilter)) domainFilter = '';
  $: normalizedName = zoneName.trim().toLowerCase();
  $: preview = zoneLabelPattern.test(normalizedName) && selectedDomain ? normalizedName + '.' + selectedDomain : '';
  $: normalizedZoneSearch = zoneSearch.trim().toLowerCase();
  $: filteredZones = zones.filter((zone) =>
    (!domainFilter || zone.apex === domainFilter) &&
    (zone.name.toLowerCase().includes(normalizedZoneSearch) || zone.apex.toLowerCase().includes(normalizedZoneSearch))
  );

  function openCreation(dialog, input) {
    if (busy) return;
    error = '';
    notice = '';
    creationError = '';
    dialog.showModal();
    input?.focus();
  }

  function fillRandomZoneName() {
    try {
      const length = Number(zoneNameLength);
      zoneName = generateZoneName(length);
      creationError = '';
      zoneInput?.focus();
    } catch (cause) {
      creationError = cause instanceof RangeError ? cause.message : 'Could not generate a zone name. Please enter one manually.';
    }
  }

  async function createZone(event) {
    event.preventDefault();
    creationError = '';
    notice = '';
    busy = true;
    let created;
    try {
      created = await request('/zones', { method: 'POST', body: JSON.stringify({ name: zoneName.trim(), apex: selectedDomain }) });
      zoneName = '';
      zoneSearch = '';
      createZoneDialog.close();
      await onZonesChanged();
      notice = 'Zone created. You can create another or open a zone below.';
    } catch (cause) { if (created) error = cause.message; else creationError = cause.message; }
    finally { busy = false; }
  }

  async function createDomain(event) {
    event.preventDefault();
    if (!isAdministrator) return;
    creationError = '';
    notice = '';
    busy = true;
    try {
      await request('/domains', { method: 'POST', body: JSON.stringify({ name: domainName.trim() }) });
      domainName = '';
      await onZonesChanged();
      createDomainDialog.close();
      notice = 'Domain added.';
    } catch (cause) { creationError = cause.message; }
    finally { busy = false; }
  }

  async function deleteZone(zone) {
    if (!isAdministrator || busy || !await confirmDialog.ask('Delete zone?', `Permanently delete “${zone.name}” and all its interactions, rules, and user access? This cannot be undone.`, 'Delete zone')) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/zones/' + zone.id, { method: 'DELETE' });
      await onZonesChanged();
      notice = 'Zone deleted.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  function openRetention(zone) {
    if (busy) return;
    error = '';
    notice = '';
    retentionError = '';
    retentionZone = zone;
    maxAgeDays = zone.retention?.max_age_days ?? 0;
    maxCount = zone.retention?.max_count ?? 0;
    retentionDialog.showModal();
  }

  async function saveRetention(event) {
    event.preventDefault();
    if (!isAdministrator || busy) return;
    retentionError = '';
    busy = true;
    try {
      await request('/zones/' + retentionZone.id + '/retention', {
        method: 'PUT',
        body: JSON.stringify({ max_age_days: maxAgeDays, max_count: maxCount }),
      });
      retentionDialog.close();
      notice = 'Interaction retention saved.';
      await onZonesChanged();
    } catch (cause) {
      if (retentionDialog.open) retentionError = cause.message;
      else error = cause.message;
    } finally { busy = false; }
  }
</script>

<ConfirmDialog bind:this={confirmDialog} />
<section class="page-heading"><div><p class="eyebrow">Administration</p><h1>Domains &amp; zones</h1><p>{isAdministrator ? 'Manage base domains and the zones that capture interactions.' : 'Create zones and open zones you have access to.'}</p></div><div class="page-actions">{#if isAdministrator}<button type="button" aria-haspopup="dialog" disabled={busy} on:click={() => openCreation(createDomainDialog, domainInput)}>Add domain</button>{/if}<button type="button" class="primary" aria-haspopup="dialog" disabled={busy || !domains.length} on:click={() => openCreation(createZoneDialog, zoneInput)}>Create zone</button></div></section>
{#if error}<div class="alert" role="alert">{error}</div>{/if}
{#if notice}<div class="success" role="status">{notice}</div>{/if}

{#if isAdministrator}
<dialog bind:this={createDomainDialog} class="form-dialog" aria-labelledby="create-domain-title" on:cancel={(event) => { if (busy) event.preventDefault(); }} on:close={() => creationError = ''}>
  <h2 id="create-domain-title">Add domain</h2>
  {#if creationError}<div class="alert" role="alert">{creationError}</div>{/if}
  <form on:submit={createDomain} class="stacked-form">
    <label>Base domain<input type="text" placeholder="example.com" maxlength="253" autocapitalize="none" spellcheck="false" autocomplete="off" required bind:value={domainName} bind:this={domainInput} /></label>
    <p class="hint">Delegate public domains to this server's nameserver before certificate provisioning.{#if import.meta.env.DEV} Local development accepts base domains ending in <code>.test</code>.{/if}</p>
    <div class="form-actions"><button type="button" disabled={busy} on:click={() => createDomainDialog.close()}>Cancel</button><button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Add domain'}</button></div>
  </form>
</dialog>

<dialog bind:this={retentionDialog} class="form-dialog" aria-labelledby="retention-title" on:cancel={(event) => { if (busy) event.preventDefault(); }}>
  <h2 id="retention-title">Interaction retention</h2>
  {#if retentionZone}<p class="hint"><code>{retentionZone.name}</code></p>{/if}
  {#if retentionError}<div class="alert" role="alert">{retentionError}</div>{/if}
  <form on:submit={saveRetention} class="stacked-form">
    <label>Maximum age in days<input type="number" min="0" max="36500" step="1" required bind:value={maxAgeDays} disabled={busy} /></label>
    <label>Maximum interactions<input type="number" min="0" max="1000000" step="1" required bind:value={maxCount} disabled={busy} /></label>
    <p class="hint">Use 0 to turn off either limit. Knock permanently deletes expired interactions and removes the oldest interactions when the count exceeds the limit. Starred interactions are protected from automatic deletion and count toward the limit; they can cause the limit to be exceeded. Saved limits also apply to existing interactions.</p>
    <div class="form-actions"><button type="button" disabled={busy} on:click={() => retentionDialog.close()}>Cancel</button><button class="primary" disabled={busy}>{busy ? 'Saving…' : 'Save retention policy'}</button></div>
  </form>
</dialog>
{/if}

<dialog bind:this={createZoneDialog} class="form-dialog" aria-labelledby="create-zone-title" on:cancel={(event) => { if (busy) event.preventDefault(); }} on:close={() => creationError = ''}>
  <h2 id="create-zone-title">Create zone</h2>
  {#if creationError}<div class="alert" role="alert">{creationError}</div>{/if}
  <form on:submit={createZone} class="stacked-form">
    <label>Zone name<input placeholder="probe" required maxlength="63" pattern="[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?" title="Use one label with letters, numbers, or interior hyphens" bind:value={zoneName} bind:this={zoneInput} /></label>
    <div class="generator-actions"><label>Random name length<input type="number" min="1" max="63" step="1" bind:value={zoneNameLength} /></label><button type="button" disabled={busy} on:click={fillRandomZoneName}>Generate zone name</button></div>
    <label>Domain<Dropdown label="Domain" bind:value={selectedDomain} options={domains.map((domain) => ({ value: domain, label: domain }))} /></label>
    <p class="hint">Enter one subdomain label, such as <code>probe</code>. HTTPS on deeper names uses the root wildcard certificate, which requires clients to accept a hostname mismatch. Nested zone names are not allowed.</p>
    {#if preview}<p class="hint">New zone: <code>{preview}</code></p>{/if}
    <div class="form-actions"><button type="button" disabled={busy} on:click={() => createZoneDialog.close()}>Cancel</button><button class="primary" disabled={busy || !selectedDomain}>{busy ? 'Creating…' : 'Create zone'}</button></div>
  </form>
</dialog>

{#if isAdministrator}
<section class="panel">
  <div class="section-head"><h2>Domains</h2><span class="list-count">{domains.length}</span></div>
  <div class="domain-list" aria-label="Configured domains">
    {#each domains as domain (domain)}<span class="domain-chip mono">{domain}</span>{/each}
    {#if !domains.length}<p class="empty-block">Add a base domain before creating a zone.</p>{/if}
  </div>
</section>
{/if}

<section class="panel">
  <div class="section-head"><h2>Zones</h2><span class="list-count">{zones.length}</span></div>
  <div class="zone-table-filters">
    <label>Search zones<input type="search" placeholder="Zone or domain" autocomplete="off" bind:value={zoneSearch} /></label>
    <label>Domain<Dropdown label="Filter by domain" bind:value={domainFilter} options={[{ value: '', label: 'All domains' }, ...domains.map((domain) => ({ value: domain, label: domain }))]} /></label>
    {#if zoneSearch || domainFilter}<button type="button" class="text-button" on:click={() => { zoneSearch = ''; domainFilter = ''; }}>Clear filters</button>{/if}
  </div>
  {#if zoneSearch || domainFilter}<p class="filter-result-count">Showing {filteredZones.length} of {zones.length} zones</p>{/if}
  <div class="table-wrap"><table><thead><tr><th>Zone</th><th>Domain</th><th></th></tr></thead><tbody>
    {#each filteredZones as zone (zone.id)}
      <tr><td><button type="button" class="zone-name-link mono" on:click={() => onOpenZone(zone.id)}>{zone.name}</button></td><td class="mono">{zone.apex}</td><td class="zone-actions"><button type="button" class="text-button" on:click={() => onOpenZone(zone.id)}>Open zone</button>{#if isAdministrator}<button type="button" class="text-button" aria-haspopup="dialog" disabled={busy} on:click={() => openRetention(zone)}>Retention</button><button type="button" class="text-button danger" disabled={busy} on:click={() => deleteZone(zone)}>Delete</button>{/if}</td></tr>
    {:else}<tr><td colspan="3" class="empty">{zones.length ? 'No zones match these filters.' : 'No zones available.'}</td></tr>{/each}
  </tbody></table></div>
</section>
