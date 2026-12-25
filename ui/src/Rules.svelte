<script>
  import { onMount } from 'svelte';
  import { request } from './api.js';
  import Dropdown from './Dropdown.svelte';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import { canManageRules } from './zoneRoles.js';

  export let zone;
  export let onShowTemplates;
  export let onShowGuide;
  let rules = [];
  const blankSchema = () => ({ variables: [], fields: {}, functions: [], operators: [] });
  const examples = {
    http: 'req.Path startsWith "/probe"',
    dns: 'dns.Type == "TXT"',
    smtp: 'smtp.From contains "@example.com"'
  };
  let schema = blankSchema();
  let schemaSequence = 0;
  let editorHost;
  let editor;
  let refreshEditorSchema;
  function emptyResponse() {
    return {
      protocol: '',
      http: { status: 200, content_type: 'text/plain; charset=utf-8', body: '' },
      dns: { type: 'TXT', value: '', ttl: 60, preference: 10 },
      smtp: { code: 250, message: 'OK' }
    };
  }
  function emptyRule() {
    return { id: 0, protocol: 'http', name: '', expression: examples.http, enabled: true, response: emptyResponse() };
  }
  let draft = emptyRule();
  let customResponse = false;
  let headerLines = '';
  function draftState() { return JSON.stringify({ draft, customResponse, headerLines }); }
  let pristine = draftState();
  let error = '';
  let notice = '';
  let confirmDialog;
  let busy = false;
  let validating = false;
  let ruleSearch = '';
  $: canEdit = canManageRules(zone.role);
  $: filteredRules = rules.filter((rule) => `${rule.name} ${rule.protocol} ${rule.expression}`.toLowerCase().includes(ruleSearch.trim().toLowerCase()));

  onMount(() => {
    let alive = true;
    loadRules();
    loadSchema(draft.protocol);
    import('./editor.js').then((editorModule) => {
      const { createEditor } = editorModule;
      refreshEditorSchema = editorModule.refreshEditorSchema;
      if (alive) editor = createEditor(editorHost, () => schema, (expression) => { draft.expression = expression; }, draft.expression);
    }).catch((cause) => { if (alive) error = cause.message; });
    return () => { alive = false; schemaSequence++; editor?.destroy(); };
  });

  async function loadSchema(protocol) {
    const current = ++schemaSequence;
    schema = blankSchema();
    try {
      const next = await request(`/rules/schema?protocol=${protocol}`);
      if (current === schemaSequence) {
        schema = next;
        refreshEditorSchema?.(editor);
      }
    } catch (cause) {
      if (current === schemaSequence) error = cause.message;
    }
  }

  async function loadRules() {
    try { rules = await request(`/rules?zone_id=${zone.id}`); }
    catch (cause) { error = cause.message; }
  }

  function setExpression(value) {
    draft.expression = value;
    if (editor) editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: value } });
  }

  async function newRule(discard = false) {
    if (!discard && draftState() !== pristine && !await confirmDialog.ask('Discard unsaved changes?', 'Your unsaved rule changes will be lost. This cannot be undone.', 'Discard changes')) return;
    draft = emptyRule();
    customResponse = false;
    headerLines = '';
    setExpression(draft.expression);
    pristine = draftState();
    loadSchema(draft.protocol);
    error = '';
    notice = '';
  }

  function changeProtocol(event) {
    draft.protocol = event.detail.value;
    customResponse = false;
    setExpression(examples[draft.protocol]);
    loadSchema(draft.protocol);
    error = '';
    notice = '';
  }

  async function editRule(rule) {
    if (draft.id === rule.id) return;
    if (draftState() !== pristine && !await confirmDialog.ask('Discard unsaved changes?', 'Your unsaved rule changes will be lost. This cannot be undone.', 'Discard changes')) return;
    const response = emptyResponse();
    if (rule.response?.protocol === 'http') response.http = { ...response.http, ...rule.response.http };
    if (rule.response?.protocol === 'dns') response.dns = { ...response.dns, ...rule.response.dns };
    if (rule.response?.protocol === 'smtp') response.smtp = { ...response.smtp, ...rule.response.smtp };
    customResponse = Boolean(rule.response?.protocol);
    headerLines = Object.entries(response.http.headers || {}).map(([name, value]) => `${name}: ${value}`).join('\n');
    draft = { id: rule.id, protocol: rule.protocol, name: rule.name, expression: rule.expression, enabled: rule.enabled, response };
    setExpression(rule.expression);
    pristine = draftState();
    loadSchema(rule.protocol);
    notice = '';
  }

  function configuredResponse() {
    if (!customResponse) return { protocol: '' };
    const protocol = draft.protocol;
    if (protocol === 'http') {
      const headers = {};
      for (const line of headerLines.split('\n')) {
        if (!line.trim()) continue;
        const colon = line.indexOf(':');
        if (colon < 1) throw new Error('Each HTTP header must use “Name: value” on its own line.');
        headers[line.slice(0, colon).trim()] = line.slice(colon + 1).trim();
      }
      return { protocol, http: { ...draft.response.http, status: Number(draft.response.http.status), headers } };
    }
    if (protocol === 'dns') {
      const dns = { ...draft.response.dns, ttl: Number(draft.response.dns.ttl), preference: Number(draft.response.dns.preference) };
      if (dns.type === 'NXDOMAIN') dns.value = '';
      return { protocol, dns };
    }
    if (protocol === 'smtp') return { protocol, smtp: { ...draft.response.smtp, code: Number(draft.response.smtp.code) } };
    throw new Error('Choose a rule protocol.');
  }

  function responseSummary(rule) {
    const response = rule.response;
    if (response?.protocol === 'http') return `HTTP ${response.http.status}`;
    if (response?.protocol === 'dns') return `DNS ${response.dns.type}`;
    if (response?.protocol === 'smtp') return `SMTP ${response.smtp.code}`;
    return 'Log match only';
  }

  async function validate() {
    error = '';
    notice = '';
    validating = true;
    try {
      await request('/rules/validate', { method: 'POST', body: JSON.stringify({ zone_id: zone.id, protocol: draft.protocol, expression: draft.expression, response: configuredResponse() }) });
      notice = 'Expression and response are valid.';
    } catch (cause) { error = cause.message; }
    finally { validating = false; }
  }

  async function save(event) {
    event.preventDefault();
    if (!canEdit) return;
    busy = true;
    error = '';
    notice = '';
    try {
      const body = JSON.stringify({ zone_id: zone.id, protocol: draft.protocol, name: draft.name, expression: draft.expression, enabled: draft.enabled, response: configuredResponse() });
      const route = draft.id ? `/rules/${draft.id}` : '/rules';
      const saved = await request(route, { method: draft.id ? 'PUT' : 'POST', body });
      draft.id = saved.id;
      pristine = draftState();
      notice = 'Rule saved.';
      await loadRules();
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  async function removeRule(rule) {
    if (!canEdit || busy || !await confirmDialog.ask('Delete rule?', `Delete “${rule.name}”? It will stop matching new interactions and any custom response will stop. This cannot be undone.`, 'Delete rule')) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request(`/rules/${rule.id}?zone_id=${zone.id}`, { method: 'DELETE' });
      if (draft.id === rule.id) await newRule(true);
      await loadRules();
      notice = 'Rule deleted.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

</script>

<ConfirmDialog bind:this={confirmDialog} />
<section class="page-heading"><div><p class="eyebrow">Automation</p><h1>Rules</h1><p>Match DNS, HTTP, and SMTP interactions and control responses.</p></div><div class="page-actions"><button type="button" on:click={onShowGuide}>Rule guide</button><button type="button" on:click={onShowTemplates}>Browse templates</button></div></section>

{#if error}<div class="alert" role="alert">{error}</div>{/if}
{#if notice}<div class="success" role="status">{notice}</div>{/if}

<div class="two-column">
  <section class="panel">
    <div class="section-head"><div><h2>Saved rules <span class="list-count">{rules.length}</span></h2><p class="subtle">Select a rule to inspect or edit it.</p></div>{#if canEdit}<button type="button" on:click={() => newRule()}>New rule</button>{/if}</div>
    <label>Search rules<input type="search" placeholder="Name, protocol, or expression" bind:value={ruleSearch} /></label>
    <div class="rule-list">
    {#each filteredRules as rule (rule.id)}
      <div class:selected={draft.id === rule.id} class="rule-row">
        <div><strong>{rule.name}</strong><span class="rule-protocol {rule.protocol}">{rule.protocol.toUpperCase()}</span><span class:muted={!rule.enabled} class="rule-state">{rule.enabled ? 'Enabled' : 'Disabled'}</span><span class="rule-response">{responseSummary(rule)}</span><p class="mono">{rule.expression}</p></div>
        <div class="row-actions"><button type="button" class="text-button" disabled={busy || draft.id === rule.id} on:click={() => editRule(rule)}>{draft.id === rule.id ? 'Selected' : 'Open'}</button>{#if canEdit}<button type="button" class="text-button danger" disabled={busy} on:click={() => removeRule(rule)}>Delete</button>{/if}</div>
      </div>
    {:else}<p class="empty-block">{rules.length ? 'No rules match your search.' : 'No rules in this zone yet. Create one to match and respond to interactions.'}</p>{/each}
    </div>
  </section>
  <section class="panel">
    <div class="section-head"><h2>{draft.id ? 'Edit rule' : 'New rule'}</h2><span class="small-note">Expr syntax</span></div>
    <form on:submit={save}>
      <div class="response-grid">
        <label>Name<input placeholder="Flag probe callbacks" maxlength="120" required bind:value={draft.name} disabled={!canEdit} /></label>
        <label>Protocol<Dropdown label="Protocol" value={draft.protocol} on:change={changeProtocol} disabled={!canEdit} options={[{ value: 'http', label: 'HTTP' }, { value: 'dns', label: 'DNS' }, { value: 'smtp', label: 'SMTP' }]} /></label>
      </div>
      <div class="field-label">Expression</div>
      <div class="editor" bind:this={editorHost}></div>
      <p class="hint">This rule only evaluates {draft.protocol.toUpperCase()} events. Use ↑/↓ to choose a suggestion, then Enter to accept. Try <code>{examples[draft.protocol]}</code>.</p>
      <div class="divider"></div>
      <h3>Custom response</h3>
      <p class="subtle">The first matching rule with a custom response controls the reply. All matching rules appear with the event in Interactions.</p>
      <label class="checkbox"><input type="checkbox" bind:checked={customResponse} disabled={!canEdit} /> Return a custom response</label>
      {#if customResponse && draft.protocol === 'http'}
        <div class="response-settings">
          <div class="response-grid">
            <label>Status code<input type="number" min="200" max="999" required bind:value={draft.response.http.status} disabled={!canEdit} /></label>
            <label>Content-Type<input placeholder="text/plain; charset=utf-8" bind:value={draft.response.http.content_type} disabled={!canEdit} /></label>
          </div>
          <label>Headers <span class="small-note">One “Name: value” per line</span><textarea rows="3" placeholder="X-Knock: matched" bind:value={headerLines} disabled={!canEdit}></textarea></label>
          <label>Body<textarea rows="7" placeholder="Response body returned to the caller" bind:value={draft.response.http.body} disabled={!canEdit}></textarea></label>
        </div>
      {:else if customResponse && draft.protocol === 'dns'}
        <div class="response-settings">
          <div class="response-grid">
            <label>Record type<Dropdown label="Record type" bind:value={draft.response.dns.type} disabled={!canEdit} options={['A', 'AAAA', 'TXT', 'CNAME', 'MX', 'NS', 'NXDOMAIN'].map((type) => ({ value: type, label: type }))} /></label>
            {#if draft.response.dns.type !== 'NXDOMAIN'}<label>TTL (seconds)<input type="number" min="0" max="4294967295" required bind:value={draft.response.dns.ttl} disabled={!canEdit} /></label>{/if}
          </div>
          {#if draft.response.dns.type !== 'NXDOMAIN'}
            <label>Record value<input placeholder={draft.response.dns.type === 'TXT' ? 'custom proof text' : 'address or target hostname'} required bind:value={draft.response.dns.value} disabled={!canEdit} /></label>
            {#if draft.response.dns.type === 'MX'}<label>MX preference<input type="number" min="0" max="65535" required bind:value={draft.response.dns.preference} disabled={!canEdit} /></label>{/if}
          {/if}
          <p class="hint">The record is returned for matching DNS query types. Active ACME challenge TXT records take precedence.</p>
        </div>
      {:else if customResponse && draft.protocol === 'smtp'}
        <div class="response-settings">
          <div class="response-grid">
            <label>DATA status<input type="number" min="100" max="999" required bind:value={draft.response.smtp.code} disabled={!canEdit} /></label>
            <label>Reply text<textarea rows="3" bind:value={draft.response.smtp.message} disabled={!canEdit}></textarea></label>
          </div>
          <p class="hint">This reply is sent after a captured SMTP message. AUTH still returns a successful login; no email is forwarded.</p>
        </div>
      {/if}
      <label class="checkbox"><input type="checkbox" bind:checked={draft.enabled} disabled={!canEdit} /> Enabled</label>
      <div class="form-actions"><button type="button" disabled={validating || busy} on:click={validate}>{validating ? 'Validating…' : 'Validate'}</button>{#if canEdit}<button type="submit" class="primary" disabled={busy || validating}>{busy ? 'Saving…' : 'Save rule'}</button>{/if}</div>
    </form>
  </section>
</div>
