<script>
  import { onDestroy, onMount, tick } from 'svelte';
  import { request } from './api.js';
  import Dropdown from './Dropdown.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import { canManageRules, zoneRoleLabel } from './zoneRoles.js';

  export let zones = [];
  export let canManageTemplates = false;
  export let onOpenRules;

  let templates = [];
  let loading = true;
  let error = '';
  let notice = '';
  let importedZoneID = 0;
  let search = '';
  let category = '';
  let selectedTemplate = null;
  let selectedZoneID = 0;
  let zoneSearch = '';
  let domainFilter = '';
  let dialogError = '';
  let busy = false;
  let importDialog;
  let zoneSearchInput;
  let confirmDialog;
  let editDialog;
  let editorHost;
  let editor;
  let editorBusy = false;
  let editError = '';
  let draft = emptyTemplate();
  let responseDraft = emptyResponse();
  let customResponse = false;
  let headerLines = '';
  let schema = { variables: [], fields: {}, functions: [], operators: [] };
  let schemaSequence = 0;
  let refreshEditorSchema;

  const examples = { http: 'req.Path startsWith "/probe"', dns: 'dns.Type == "TXT"', smtp: 'smtp.From contains "@example.com"' };

  function emptyResponse() {
    return {
      http: { status: 200, content_type: 'text/plain; charset=utf-8', body: '' },
      dns: { type: 'TXT', value: '', ttl: 60, preference: 10 },
      smtp: { code: 250, message: 'OK' }
    };
  }

  function emptyTemplate() {
    return { id: '', name: '', category: '', description: '', usage: '', rule: { protocol: 'http', expression: 'req.Path startsWith "/probe"', response: { protocol: '' } } };
  }

  $: categories = [...new Set(templates.map((template) => template.category))];
  $: if (category && !categories.includes(category)) category = '';
  $: normalizedSearch = search.trim().toLowerCase();
  $: filteredTemplates = templates.filter((template) =>
    (!category || template.category === category) &&
    `${template.name} ${template.category} ${template.description} ${template.usage} ${template.rule.protocol} ${template.rule.expression}`.toLowerCase().includes(normalizedSearch)
  );
  $: editableZones = zones.filter((zone) => canManageRules(zone.role));
  $: availableDomains = [...new Set(editableZones.map((zone) => zone.apex))].sort();
  $: if (domainFilter && !availableDomains.includes(domainFilter)) domainFilter = '';
  $: normalizedZoneSearch = zoneSearch.trim().toLowerCase();
  $: filteredZones = editableZones.filter((zone) =>
    (!domainFilter || zone.apex === domainFilter) &&
    (zone.name.toLowerCase().includes(normalizedZoneSearch) || zone.apex.toLowerCase().includes(normalizedZoneSearch))
  );
  $: chosenZone = editableZones.find((zone) => zone.id === selectedZoneID);
  $: importedZone = zones.find((zone) => zone.id === importedZoneID);

  onMount(async () => {
    try { templates = await request('/templates'); }
    catch (cause) { error = cause.message; }
    finally { loading = false; }
  });

  onDestroy(() => { schemaSequence++; editor?.destroy(); editor = null; });

  async function loadSchema(protocol) {
    const current = ++schemaSequence;
    schema = { variables: [], fields: {}, functions: [], operators: [] };
    try {
      const next = await request(`/rules/schema?protocol=${protocol}`);
      if (current === schemaSequence) {
        schema = next;
        refreshEditorSchema?.(editor);
      }
    } catch (cause) {
      if (current === schemaSequence) editError = cause.message;
    }
  }

  function setExpression(value) {
    draft.rule.expression = value;
    if (editor) editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: value } });
  }

  async function openEditor(template = null) {
    if (!canManageTemplates) return;
    draft = template ? structuredClone(template) : emptyTemplate();
    responseDraft = emptyResponse();
    const response = draft.rule.response || { protocol: '' };
    if (response.protocol === 'http') responseDraft.http = { ...responseDraft.http, ...response.http };
    if (response.protocol === 'dns') responseDraft.dns = { ...responseDraft.dns, ...response.dns };
    if (response.protocol === 'smtp') responseDraft.smtp = { ...responseDraft.smtp, ...response.smtp };
    customResponse = Boolean(response.protocol);
    headerLines = Object.entries(responseDraft.http.headers || {}).map(([name, value]) => `${name}: ${value}`).join('\n');
    editError = '';
    editDialog.showModal();
    loadSchema(draft.rule.protocol);
    await tick();
    try {
      const editorModule = await import('./editor.js');
      const { createEditor } = editorModule;
      refreshEditorSchema = editorModule.refreshEditorSchema;
      if (editDialog.open) editor = createEditor(editorHost, () => schema, (expression) => { draft.rule.expression = expression; }, draft.rule.expression);
    } catch (cause) { if (editDialog.open) editError = cause.message; }
  }

  function changeProtocol(event) {
    draft.rule.protocol = event.detail.value;
    customResponse = false;
    setExpression(examples[draft.rule.protocol]);
    loadSchema(draft.rule.protocol);
  }

  function configuredResponse() {
    if (!customResponse) return { protocol: '' };
    const protocol = draft.rule.protocol;
    if (protocol === 'http') {
      const headers = {};
      for (const line of headerLines.split('\n')) {
        if (!line.trim()) continue;
        const colon = line.indexOf(':');
        if (colon < 1) throw new Error('Each HTTP header must use “Name: value” on its own line.');
        headers[line.slice(0, colon).trim()] = line.slice(colon + 1).trim();
      }
      return { protocol, http: { ...responseDraft.http, status: Number(responseDraft.http.status), headers } };
    }
    if (protocol === 'dns') {
      const dns = { ...responseDraft.dns, ttl: Number(responseDraft.dns.ttl), preference: Number(responseDraft.dns.preference) };
      if (dns.type === 'NXDOMAIN') dns.value = '';
      return { protocol, dns };
    }
    return { protocol, smtp: { ...responseDraft.smtp, code: Number(responseDraft.smtp.code) } };
  }

  async function saveTemplate(event) {
    event.preventDefault();
    if (!canManageTemplates || editorBusy) return;
    editorBusy = true;
    editError = '';
    try {
      const body = JSON.stringify({
        name: draft.name, category: draft.category, description: draft.description, usage: draft.usage,
        rule: { protocol: draft.rule.protocol, expression: draft.rule.expression, response: configuredResponse() }
      });
      const saved = await request(draft.id ? `/templates/${encodeURIComponent(draft.id)}` : '/templates', {
        method: draft.id ? 'PUT' : 'POST', body
      });
      templates = await request('/templates');
      importedZoneID = 0;
      notice = `Saved “${saved.name}”.`;
      error = '';
      editDialog.close();
    } catch (cause) { editError = cause.message; }
    finally { editorBusy = false; }
  }

  async function removeTemplate(template) {
    if (!canManageTemplates || editorBusy || busy || !await confirmDialog.ask('Delete template for everyone?', `Remove “${template.name}” from the shared catalog? Existing zone rules will stay in place.`, 'Delete template')) return;
    error = '';
    notice = '';
    editorBusy = true;
    try {
      await request(`/templates/${encodeURIComponent(template.id)}`, { method: 'DELETE' });
      templates = await request('/templates');
      importedZoneID = 0;
      notice = `Deleted “${template.name}”.`;
    } catch (cause) { error = cause.message; }
    finally { editorBusy = false; }
  }

  async function openImport(template) {
    selectedTemplate = template;
    selectedZoneID = 0;
    zoneSearch = '';
    domainFilter = '';
    dialogError = '';
    importDialog.showModal();
    await tick();
    zoneSearchInput?.focus();
  }

  async function importSelected() {
    if (!selectedTemplate || !chosenZone || busy) return;
    busy = true;
    dialogError = '';
    error = '';
    const template = selectedTemplate;
    const zone = chosenZone;
    try {
      const result = await request(`/templates/${template.id}/import`, {
        method: 'POST', body: JSON.stringify({ zone_id: zone.id })
      });
      importedZoneID = zone.id;
      notice = `Imported “${result.rule.name}” into ${zone.name}.`;
      importDialog.close();
    } catch (cause) { dialogError = cause.message; }
    finally { busy = false; }
  }
</script>

<ConfirmDialog bind:this={confirmDialog} />
<section class="page-heading"><div><p class="eyebrow">Automation</p><h1>Rule templates</h1><p>Create zone rules from reusable templates.</p></div>{#if canManageTemplates}<button type="button" class="primary" on:click={() => openEditor()}>Add template</button>{/if}</section>
{#if error}<div class="alert" role="alert">{error}</div>{/if}
{#if notice}<div class="success template-import-notice" role="status"><span>{notice}</span>{#if importedZone}<button type="button" class="text-button" on:click={() => onOpenRules(importedZone.id)}>Open zone rules</button>{/if}</div>{/if}

<section class="panel">
  <div class="section-head"><div><h2>Template catalog <span class="list-count">{templates.length}</span></h2><p class="subtle">The Administrator and users with Manage rule templates permission manage this catalog for everyone. Each import creates an enabled rule in the selected zone.</p></div></div>
  <div class="template-filters">
    <label>Search templates<input type="search" placeholder="Vulnerability, protocol, or test case" autocomplete="off" bind:value={search} /></label>
    <label>Category<Dropdown label="Filter by category" bind:value={category} options={[{ value: '', label: 'All categories' }, ...categories.map((name) => ({ value: name, label: name }))]} /></label>
    {#if search || category}<button type="button" class="text-button" on:click={() => { search = ''; category = ''; }}>Clear filters</button>{/if}
  </div>
  {#if search || category}<p class="filter-result-count">Showing {filteredTemplates.length} of {templates.length} templates</p>{/if}
  {#if loading}<p class="empty-block">Loading templates…</p>
  {:else if !templates.length}<p class="empty-block">No templates available. The Administrator or a user with Manage rule templates permission can add shared templates here.</p>
  {:else}
    <div class="template-grid">
      {#each filteredTemplates as template (template.id)}
        <article class="template-card">
          <div class="template-card-top">
            <span class="template-category">{template.category}</span>
            <div class="template-card-meta"><span class="rule-protocol {template.rule.protocol}">{template.rule.protocol.toUpperCase()}</span><span class="small-note">Shared</span></div>
          </div>
          <h3>{template.name}</h3>
          <p class="template-description">{template.description}</p>
          <div class="template-rule" aria-label="Rule for {template.name}">
            <strong>Rule expression</strong>
            <code>{template.rule.expression}</code>
            {#if template.rule.response?.protocol === 'http'}<span>Returns HTTP {template.rule.response.http.status}{#if template.rule.response.http.headers?.Location} → {template.rule.response.http.headers.Location}{/if}</span>
            {:else if template.rule.response?.protocol === 'dns'}<span>Returns DNS {template.rule.response.dns.type}</span>
            {:else if template.rule.response?.protocol === 'smtp'}<span>Returns SMTP {template.rule.response.smtp.code}</span>
            {:else}<span>Records matching interactions</span>{/if}
          </div>
          <div class="template-usage"><strong>How to probe</strong><p>{template.usage}</p></div>
          <div class="template-card-actions"><button type="button" class="primary" aria-haspopup="dialog" on:click={() => openImport(template)}>Import to zone</button>{#if canManageTemplates}<button type="button" disabled={editorBusy} on:click={() => openEditor(template)}>Edit</button><button type="button" class="text-button danger" disabled={editorBusy} on:click={() => removeTemplate(template)}>Delete</button>{/if}</div>
        </article>
      {:else}<p class="empty-block">No templates match these filters.</p>{/each}
    </div>
  {/if}
</section>

<dialog bind:this={editDialog} class="form-dialog template-edit-dialog" aria-labelledby="template-edit-title" on:cancel={(event) => { if (editorBusy) event.preventDefault(); }} on:close={() => { editor?.destroy(); editor = null; schemaSequence++; editError = ''; }}>
  <div class="section-head"><div><p class="eyebrow">{draft.id ? 'Edit template' : 'New template'}</p><h2 id="template-edit-title">{draft.id ? draft.name : 'Add template'}</h2></div></div>
  {#if editError}<div class="alert" role="alert">{editError}</div>{/if}
  <form class="template-edit-form" on:submit={saveTemplate}>
    <div class="response-grid">
      <label>Name<input maxlength="120" required bind:value={draft.name} placeholder="Callback test" /></label>
      <label>Category<input maxlength="80" required bind:value={draft.category} placeholder="Smoke test" /></label>
    </div>
    <label>Description<textarea rows="2" maxlength="500" bind:value={draft.description} placeholder="What this template captures"></textarea></label>
    <label>Probe instructions<textarea rows="2" maxlength="1000" bind:value={draft.usage} placeholder={'Use https://{zone}/probe as the callback target.'}></textarea></label>
    <label>Protocol<Dropdown label="Protocol" value={draft.rule.protocol} on:change={changeProtocol} options={[{ value: 'http', label: 'HTTP' }, { value: 'dns', label: 'DNS' }, { value: 'smtp', label: 'SMTP' }]} /></label>
    <div class="field-label">Rule expression</div>
    <div class="editor" bind:this={editorHost}></div>
    <p class="hint">Try <code>{examples[draft.rule.protocol]}</code>. The expression is checked when you save.</p>
    <div class="divider"></div>
    <h3>Custom response</h3>
    <label class="checkbox"><input type="checkbox" bind:checked={customResponse} /> Return a custom response</label>
    {#if customResponse && draft.rule.protocol === 'http'}
      <div class="response-settings">
        <div class="response-grid">
          <label>Status code<input type="number" min="200" max="999" required bind:value={responseDraft.http.status} /></label>
          <label>Content-Type<input bind:value={responseDraft.http.content_type} /></label>
        </div>
        <label>Headers <span class="small-note">One “Name: value” per line</span><textarea rows="3" bind:value={headerLines}></textarea></label>
        <label>Body<textarea rows="5" bind:value={responseDraft.http.body}></textarea></label>
      </div>
    {:else if customResponse && draft.rule.protocol === 'dns'}
      <div class="response-settings">
        <div class="response-grid">
          <label>Record type<Dropdown label="Record type" bind:value={responseDraft.dns.type} options={['A', 'AAAA', 'TXT', 'CNAME', 'MX', 'NS', 'NXDOMAIN'].map((type) => ({ value: type, label: type }))} /></label>
          {#if responseDraft.dns.type !== 'NXDOMAIN'}<label>TTL (seconds)<input type="number" min="0" max="4294967295" required bind:value={responseDraft.dns.ttl} /></label>{/if}
        </div>
        {#if responseDraft.dns.type !== 'NXDOMAIN'}
          <label>Record value<input required bind:value={responseDraft.dns.value} /></label>
          {#if responseDraft.dns.type === 'MX'}<label>MX preference<input type="number" min="0" max="65535" required bind:value={responseDraft.dns.preference} /></label>{/if}
        {/if}
      </div>
    {:else if customResponse && draft.rule.protocol === 'smtp'}
      <div class="response-settings">
        <div class="response-grid">
          <label>DATA status<input type="number" min="100" max="999" required bind:value={responseDraft.smtp.code} /></label>
          <label>Reply text<textarea rows="3" bind:value={responseDraft.smtp.message}></textarea></label>
        </div>
      </div>
    {/if}
    <div class="form-actions"><button type="button" disabled={editorBusy} on:click={() => editDialog.close()}>Cancel</button><button type="submit" class="primary" disabled={editorBusy}>{editorBusy ? 'Saving…' : 'Save template'}</button></div>
  </form>
</dialog>

<dialog bind:this={importDialog} class="form-dialog template-import-dialog" aria-labelledby="template-import-title" on:cancel={(event) => { if (busy) event.preventDefault(); }} on:close={() => { dialogError = ''; selectedTemplate = null; }}>
  {#if selectedTemplate}
    <div class="section-head"><div><p class="eyebrow">Import template</p><h2 id="template-import-title">{selectedTemplate.name}</h2><p class="subtle">Choose a zone for this rule. You can edit it after importing.</p></div></div>
    {#if dialogError}<div class="alert" role="alert">{dialogError}</div>{/if}
    <div class="zone-table-filters">
      <label>Search zones<input type="search" placeholder="Zone or domain" autocomplete="off" bind:value={zoneSearch} bind:this={zoneSearchInput} /></label>
      <label>Domain<Dropdown label="Filter by domain" bind:value={domainFilter} options={[{ value: '', label: 'All domains' }, ...availableDomains.map((domain) => ({ value: domain, label: domain }))]} /></label>
      {#if zoneSearch || domainFilter}<button type="button" class="text-button" on:click={() => { zoneSearch = ''; domainFilter = ''; }}>Clear filters</button>{/if}
    </div>
    {#if zoneSearch || domainFilter}<p class="filter-result-count">Showing {filteredZones.length} of {editableZones.length} zones</p>{/if}
    <div class="table-wrap template-zone-table"><table><thead><tr><th>Zone</th><th>Domain</th><th>Role</th><th></th></tr></thead><tbody>
      {#each filteredZones as zone (zone.id)}
        <tr class:selected={selectedZoneID === zone.id}><td class="mono">{zone.name}</td><td class="mono">{zone.apex}</td><td>{zoneRoleLabel(zone.role)}</td><td class="zone-actions"><button type="button" class="text-button" disabled={busy} aria-pressed={selectedZoneID === zone.id} on:click={() => selectedZoneID = zone.id}>{selectedZoneID === zone.id ? 'Selected' : 'Select'}</button></td></tr>
      {:else}<tr><td colspan="4" class="empty">{editableZones.length ? 'No zones match these filters.' : 'No zones with rule editing access are available.'}</td></tr>{/each}
    </tbody></table></div>
    {#if chosenZone}<p class="template-target"><strong>Selected:</strong> <span class="mono">{chosenZone.name}</span><br /><span class="subtle">{selectedTemplate.usage.replaceAll('{zone}', chosenZone.name)}</span></p>{/if}
    <div class="form-actions"><button type="button" disabled={busy} on:click={() => importDialog.close()}>Cancel</button><button type="button" class="primary" disabled={busy || !chosenZone} on:click={importSelected}>{busy ? 'Importing…' : 'Import rule'}</button></div>
  {/if}
</dialog>
