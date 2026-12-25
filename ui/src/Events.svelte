<script>
  import { onMount, tick } from 'svelte';
  import { request } from './api.js';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import EventDetail from './EventDetail.svelte';
  import Dropdown from './Dropdown.svelte';
  import { formatTimestamp, defaultTimeZone } from './time.js';
  import { canDeleteInteractions } from './zoneRoles.js';

  const pageSizes = [10, 25, 50, 100];
  const pageSizeStorageKey = 'knock.interactions.pageSize';

  export let zone;
  export let timeZone = defaultTimeZone;
  let pageSize = 10;
  let events = [];
  let eventList;
  let detailPane;
  let selected = null;
  let detailDialog;
  let popupOpen = false;
  let detailLoadingID = 0;
  let detailGeneration = 0;
  let pendingEventID = 0;
  let popupRequested = false;
  let loading = true;
  let refreshing = false;
  let error = '';
  let deleteNotice = '';
  let confirmDialog;
  let checkedEventIDs = [];
  let deleting = false;
  let destroyed = false;
  let search = '';
  let regexMode = false;
  let protocol = '';
  let matchFilter = '';
  let starFilter = '';
  let starringID = 0;
  let field = '';
  let value = '';
  let advanced = false;
  let live = true;
  let history = [];
  let lastUpdated = null;
  let currentTimeZoneAbbr = '';
  let timer;
  let sequence = 0;
  let cursor = 0;
  let hasOlder = false;
  let hasSnapshot = false;
  let inFlight = null;
  $: activeFilters = [search, protocol, matchFilter, starFilter, field].filter(Boolean).length;
  $: canDelete = canDeleteInteractions(zone.role);
  $: selectionDisabled = loading || refreshing || deleting || !!timer;

  onMount(() => {
    try {
      const savedPageSize = Number(localStorage.getItem(pageSizeStorageKey));
      if (pageSizes.includes(savedPageSize)) pageSize = savedPageSize;
    } catch (cause) {
      console.warn('Could not read the interaction page size preference.', cause);
    }
    loadEvents();
    const interval = setInterval(() => {
      if (live && !checkedEventIDs.length && !deleting && !starringID && history.length === 0 && !selected && !detailLoadingID && document.visibilityState === 'visible' && !inFlight && !timer) {
        loadEvents({ background: true, incremental: hasSnapshot });
      }
    }, 3000);
    return () => { destroyed = true; clearInterval(interval); clearTimeout(timer); cancelLoad(); detailGeneration++; };
  });

  function cancelLoad() {
    sequence++;
    inFlight?.abort();
    inFlight = null;
    refreshing = false;
  }

  async function loadEvents({ background = false, incremental = false } = {}) {
    if (background && inFlight) return;
    cancelLoad();
    const requestNumber = ++sequence;
    const controller = new AbortController();
    inFlight = controller;
    if (!background) refreshing = true;
    const params = new URLSearchParams({ zone_id: String(zone.id), limit: String(pageSize + 1) });
    if (search.trim()) params.set(regexMode ? 'regex' : 'search', search.trim());
    if (protocol) params.set('protocol', protocol);
    if (matchFilter === 'matched') params.set('matched', 'true');
    if (starFilter === 'starred') params.set('starred', 'true');
    if (field && value.trim()) { params.set('field', field); params.set('value', value.trim()); }
    if (history.length) params.set('before', String(history.at(-1)));
    else if (incremental) params.set('after', String(cursor));
    try {
      const result = await request(`/events?${params}`, { signal: controller.signal });
      if (requestNumber === sequence) {
        currentTimeZoneAbbr = result.time_zone_abbr || '';
        if (incremental) {
          if (result.events.length) {
            const merged = [...result.events, ...events];
            hasOlder = hasOlder || merged.length > pageSize;
            events = merged.slice(0, pageSize);
            lastUpdated = new Date();
          }
        } else {
          hasOlder = result.events.length > pageSize;
          events = result.events.slice(0, pageSize);
          checkedEventIDs = checkedEventIDs.filter((id) => events.some((event) => event.id === id));
          if (!history.length) {
            hasSnapshot = true;
            lastUpdated = new Date();
          }
        }
        if (!history.length) cursor = result.cursor;
        if ((selected || detailLoadingID) && !events.some((event) => event.id === (selected?.id || detailLoadingID))) clearSelection();
        error = '';
      }
    } catch (cause) {
      if (requestNumber === sequence) error = cause.message;
    } finally {
      if (requestNumber === sequence) { loading = false; refreshing = false; inFlight = null; }
    }
  }

  function applyFilters() {
    clearTimeout(timer);
    cancelLoad();
    hasSnapshot = false;
    checkedEventIDs = [];
    timer = setTimeout(() => { timer = null; history = []; clearSelection(); loadEvents(); }, 300);
  }

  function toggleRegexMode() {
    regexMode = !regexMode;
    if (search.trim()) applyFilters();
  }

  function clearFilters() {
    clearTimeout(timer);
    timer = null;
    hasSnapshot = false;
    search = protocol = matchFilter = starFilter = field = value = '';
    regexMode = false;
    history = [];
    checkedEventIDs = [];
    clearSelection();
    loadEvents();
  }

  function changePageSize(event) {
    const nextPageSize = Number(event.detail.value);
    if (!pageSizes.includes(nextPageSize) || nextPageSize === pageSize) return;
    pageSize = nextPageSize;
    try {
      localStorage.setItem(pageSizeStorageKey, String(pageSize));
    } catch (cause) {
      console.warn('Could not save the interaction page size preference.', cause);
    }
    clearTimeout(timer);
    timer = null;
    cancelLoad();
    history = [];
    checkedEventIDs = [];
    hasSnapshot = false;
    clearSelection();
    loadEvents();
  }

  function clearSelection() {
    detailGeneration++;
    pendingEventID = 0;
    popupRequested = false;
    popupOpen = false;
    detailLoadingID = 0;
    selected = null;
    detailDialog?.close();
  }

  async function closeDetails() {
    const eventID = selected?.id || detailLoadingID;
    const listScrollTop = eventList?.scrollTop;
    const pageScrollX = window.scrollX;
    const pageScrollY = window.scrollY;
    clearSelection();
    await tick();
    if (eventList) {
      eventList.scrollTop = listScrollTop;
      const row = eventList.querySelector(`[data-event-id="${eventID}"]`);
      row?.focus({ preventScroll: true });
      if (window.matchMedia('(max-width: 1100px)').matches) {
        row?.scrollIntoView({ block: 'center' });
        return;
      }
    }
    window.scrollTo(pageScrollX, pageScrollY);
  }

  async function showEvent(event, popup = false) {
    error = '';
    if (selected?.id === event.id && !detailLoadingID) {
      if (popup) { popupOpen = true; await tick(); if (!detailDialog.open) detailDialog.showModal(); }
      return;
    }
    if (popup) popupRequested = true;
    if (pendingEventID === event.id) return;
    const generation = ++detailGeneration;
    pendingEventID = event.id;
    popupRequested = popup;
    detailLoadingID = event.id;
    selected = null;
    try {
      const params = new URLSearchParams({ zone_id: String(zone.id) });
      const detail = await request(`/events/${event.id}?${params}`);
      if (generation !== detailGeneration) return;
      selected = detail;
      await tick();
      if (generation !== detailGeneration) return;
      detailPane?.querySelector('.event-detail-content')?.scrollTo(0, 0);
      if (!popupRequested && window.matchMedia('(max-width: 1100px)').matches) detailPane?.scrollIntoView({ block: 'start' });
      if (popupRequested) {
        popupOpen = true;
        await tick();
        if (generation === detailGeneration && !detailDialog.open) detailDialog.showModal();
      }
    } catch (cause) { if (generation === detailGeneration) error = cause.message; }
    finally { if (generation === detailGeneration) { detailLoadingID = 0; pendingEventID = 0; popupRequested = false; } }
  }

  function older() {
    const cursor = events.at(-1)?.id;
    if (!cursor) return;
    history = [...history, cursor];
    checkedEventIDs = [];
    clearSelection();
    loadEvents();
  }

  function previous() {
    if (!history.length) return;
    history = history.slice(0, -1);
    checkedEventIDs = [];
    clearSelection();
    loadEvents();
  }

  function latest() {
    history = [];
    checkedEventIDs = [];
    clearSelection();
    loadEvents();
  }

  function checkEvent(id, checked) {
    if (inFlight) cancelLoad();
    checkedEventIDs = checked ? [...checkedEventIDs, id] : checkedEventIDs.filter((selectedID) => selectedID !== id);
    deleteNotice = '';
  }

  function checkPage(checked) {
    if (inFlight) cancelLoad();
    checkedEventIDs = checked ? events.map((event) => event.id) : [];
    deleteNotice = '';
  }

  async function toggleStar(event) {
    if (!canDelete || starringID) return;
    if (inFlight) cancelLoad();
    starringID = event.id;
    error = '';
    try {
      const result = await request(`/events/${event.id}/star?zone_id=${zone.id}`, {
        method: 'PUT', body: JSON.stringify({ starred: !event.starred }),
      });
      if (destroyed) return;
      events = events.map((entry) => entry.id === event.id ? { ...entry, starred: result.starred } : entry);
      if (selected?.id === event.id) selected = { ...selected, starred: result.starred };
      if (starFilter && !result.starred) await loadEvents();
    } catch (cause) {
      if (!destroyed) error = cause.message;
    } finally { starringID = 0; }
  }

  async function deleteSelected() {
    const ids = checkedEventIDs;
    if (!canDelete || selectionDisabled || !ids.length) return;
    const subject = ids.length === 1 ? '1 interaction' : `${ids.length} interactions`;
    const message = events.some((event) => ids.includes(event.id) && event.starred) ? 'This permanently removes the selected interactions, including starred interactions, and their rule matches.' : 'This permanently removes the selected interactions and their rule matches.';
    const confirmed = await confirmDialog.ask(`Delete ${subject}?`, message, 'Delete interactions');
    if (!confirmed || destroyed || !canDelete) return;
    deleting = true;
    error = '';
    deleteNotice = '';
    try {
      const { deleted } = await request(`/events/delete?zone_id=${zone.id}`, {
        method: 'POST', body: JSON.stringify({ ids }),
      });
      if (destroyed) return;
      events = events.filter((event) => !ids.includes(event.id));
      checkedEventIDs = [];
      if (ids.includes(selected?.id || detailLoadingID)) clearSelection();
      deleteNotice = deleted ? `Deleted ${deleted} interaction${deleted === 1 ? '' : 's'}.` : 'The selected interactions were already gone.';
      await loadEvents();
    } catch (cause) {
      if (!destroyed) error = cause.message;
    } finally { deleting = false; }
  }

  function decodeBytes(encoded) {
    if (!encoded) return '';
    try {
      const bytes = Uint8Array.from(atob(encoded), (character) => character.charCodeAt(0));
      return new TextDecoder().decode(bytes);
    } catch { return '(payload could not be decoded)'; }
  }

  function payloadText(data) {
    return decodeBytes(data?.body || data?.raw);
  }

  function packetHex(encoded) {
    if (!encoded) return '';
    try {
      const bytes = Uint8Array.from(atob(encoded), (character) => character.charCodeAt(0));
      return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join(' ');
    } catch { return '(packet could not be decoded)'; }
  }

  function requestText(event) {
    const data = event.data || {};
    if (event.protocol === 'http') {
      if (data.malformed) {
        const requestLine = decodeBytes(data.raw_request_line).replace(/[\r\n]+$/, '') || `${data.method || 'GET'} ${data.path || '/'} ${data.proto || 'HTTP/1.1'}`;
        const headers = decodeBytes(data.raw_headers) || Object.entries(data.headers || {}).flatMap(([name, values]) => (Array.isArray(values) ? values : [values]).map((value) => `${name}: ${value}`)).join('\r\n');
        const trailers = decodeBytes(data.raw_trailers);
        const separator = headers.endsWith('\r\n\r\n') || headers.endsWith('\n\n') ? '' : '\r\n';
        const notes = [data.parse_error && `[request header parse error: ${data.parse_error}]`, data.trailer_parse_error && `[trailer parse error: ${data.trailer_parse_error}]`, data.headers_truncated && '[request headers truncated at 64 KiB]', data.trailers_truncated && '[request trailers truncated at 64 KiB]', data.truncated && '[request body truncated at 64 KiB]'].filter(Boolean);
        return `${requestLine}\r\n${headers}${separator}${payloadText(data)}${trailers ? `\r\n${trailers}` : ''}${notes.length ? `\r\n${notes.join('\r\n')}` : ''}`;
      }
      const lines = [`${data.method || 'GET'} ${data.path || '/'} ${data.proto || 'HTTP/1.1'}`, `Host: ${data.host_header || event.host}`];
      for (const [name, values] of Object.entries(data.headers || {}).sort(([a], [b]) => a.localeCompare(b))) {
        if (name.toLowerCase() === 'host') continue;
        for (const value of Array.isArray(values) ? values : [values]) lines.push(`${name}: ${value}`);
      }
      lines.push('', payloadText(data));
      if (data.truncated) lines.push('\n[request body truncated at 64 KiB]');
      return lines.join('\r\n');
    }
    if (event.protocol === 'dns') {
      if (event.kind === 'invalid') {
        return `Parse error: ${data.parse_error || 'invalid DNS packet'}\nRaw packet: ${packetHex(data.raw)}`;
      }
      return `;; QUESTION SECTION:\n;${event.host}.\t${data.class || 'IN'}\t${data.type || 'UNKNOWN'}`;
    }
    if (event.protocol === 'smtp' && event.kind === 'command') {
      return decodeBytes(data.raw_command) || `${data.command || ''} ${data.argument || ''}`.trim() || '(empty SMTP command)';
    }
    if (event.protocol === 'smtp' && event.kind === 'message') {
      const lines = [`MAIL FROM:<${data.from || ''}>`, ...(data.to || []).map((recipient) => `RCPT TO:<${recipient}>`), 'DATA', payloadText(data)];
      if (data.truncated) lines.push('[message truncated at 64 KiB]');
      else lines.push('.');
      return lines.join('\r\n');
    }
    if (event.protocol === 'smtp' && event.kind === 'auth_step') {
      return `AUTH ${data.mechanism || ''} step: ${decodeBytes(data.raw_token)}`;
    }
    if (event.protocol === 'smtp' && event.kind === 'auth') {
      if (data.raw_token) return `AUTH ${data.mechanism || ''} ${decodeBytes(data.raw_token)}`.trim();
      return `AUTH ${data.mechanism || ''}\nUsername: ${data.username || ''}\nPassword: ${data.password || ''}${data.identity ? `\nIdentity: ${data.identity}` : ''}`;
    }
    return payloadText(data) || '(request unavailable)';
  }

</script>

{#if canDelete}<ConfirmDialog bind:this={confirmDialog} />{/if}
<section class="page-heading event-heading">
  <h1>Interactions</h1>
  <div class="page-actions">
    <span class:paused={!live || history.length > 0 || selected || detailLoadingID || checkedEventIDs.length || deleting} class="live-indicator" role="status"><span></span>{history.length ? 'Browsing history' : selected || detailLoadingID ? 'Viewing details' : live && !checkedEventIDs.length && !deleting ? 'Live · 3 s' : 'Paused'}</span>
    <button type="button" on:click={() => { live = !live; if (live && !history.length && !checkedEventIDs.length) loadEvents(); }}>{live ? 'Pause' : 'Resume'}</button>
    <button type="button" disabled={refreshing || deleting} on:click={() => loadEvents()}>{refreshing ? 'Refreshing…' : 'Refresh'}</button>
  </div>
</section>

<section class="panel event-panel">
  <div class="filters-top">
    <div class="search-field">
      <label for="interaction-search">Search interactions</label>
      <div class="search-input-wrap">
        <input id="interaction-search" type="search" placeholder={regexMode ? 'Regex for host, address, or payload' : 'Search host, address, or payload'} maxlength="256" spellcheck="false" bind:value={search} on:input={applyFilters} />
        <button type="button" class="regex-toggle" class:active={regexMode} aria-label="Use regular expression" aria-pressed={regexMode} title={regexMode ? 'Regular expression search on' : 'Use regular expression'} on:click={toggleRegexMode}>.*</button>
      </div>
    </div>
    <label>Protocol<Dropdown label="Protocol" bind:value={protocol} on:change={applyFilters} options={[{ value: '', label: 'All protocols' }, { value: 'dns', label: 'DNS' }, { value: 'http', label: 'HTTP' }, { value: 'smtp', label: 'SMTP' }]} /></label>
    <button type="button" class:active={advanced} class="filter-toggle" aria-expanded={advanced} on:click={() => advanced = !advanced}>More filters{activeFilters ? ` · ${activeFilters}` : ''}</button>
    {#if activeFilters}<button type="button" class="text-button" on:click={clearFilters}>Clear all</button>{/if}
  </div>
  {#if advanced}
    <div class="filter-grid advanced-filters">
      <label>Starred<Dropdown label="Starred" bind:value={starFilter} on:change={applyFilters} options={[{ value: '', label: 'All interactions' }, { value: 'starred', label: 'Starred only' }]} /></label>
      <label>Rule match<Dropdown label="Rule match" bind:value={matchFilter} on:change={applyFilters} options={[{ value: '', label: 'All interactions' }, { value: 'matched', label: 'Matched a rule' }]} /></label>
      <label>Field<Dropdown label="Field" bind:value={field} on:change={applyFilters} options={[{ value: '', label: 'Any field' }, { value: 'method', label: 'HTTP method' }, { value: 'dns_type', label: 'DNS type' }, { value: 'smtp_from', label: 'SMTP sender' }, { value: 'remote_addr', label: 'Remote address' }]} /></label>
      <label>Exact value<input placeholder="Field value" maxlength="256" bind:value={value} on:input={applyFilters} disabled={!field} /></label>
    </div>
  {/if}
  {#if error}<div class="alert" role="alert">{error}</div>{/if}
  {#if deleteNotice}<div class="success" role="status">{deleteNotice}</div>{/if}
  <div class="event-workspace" class:with-detail={selected || detailLoadingID}>
    <div class="event-results">
      <div class="table-meta"><span>{loading ? 'Loading interactions…' : `${events.length} interaction${events.length === 1 ? '' : 's'} on this page`}</span><span>Select a row for details · Double-click for dialog{#if lastUpdated} · Updated {formatTimestamp(lastUpdated, currentTimeZoneAbbr, timeZone)}{/if}</span></div>
      {#if canDelete && (checkedEventIDs.length || deleting)}
        <div class="event-selection-actions"><button type="button" class="danger-button" disabled={selectionDisabled} on:click={deleteSelected}>{deleting ? 'Deleting…' : `Delete selected (${checkedEventIDs.length})`}</button></div>
      {/if}
      <div bind:this={eventList} class="event-list" aria-label="Interactions">
        <div class="event-list-header">
          {#if canDelete}<span class="checkbox event-select"><input type="checkbox" aria-label="Select all interactions on this page" checked={events.length > 0 && checkedEventIDs.length === events.length} indeterminate={checkedEventIDs.length > 0 && checkedEventIDs.length < events.length} disabled={selectionDisabled || !events.length} on:change={(event) => checkPage(event.currentTarget.checked)} /></span>{/if}
          <span class="event-star-space" aria-hidden="true"></span>
          <div class="event-list-head" aria-hidden="true"><span>Timestamp</span><span>Protocol</span><span>Host</span><span>Remote address</span><span>Matched rules</span></div>
        </div>
        {#each events as event (event.id)}
          <div class="event-list-entry">
          {#if canDelete}<span class="checkbox event-select"><input type="checkbox" aria-label={`Select interaction ${event.id}`} checked={checkedEventIDs.includes(event.id)} disabled={selectionDisabled} on:change={(change) => checkEvent(event.id, change.currentTarget.checked)} /></span>{/if}
          {#if canDelete}
            <button type="button" class="event-star" class:starred={event.starred} aria-label={`${event.starred ? 'Unstar' : 'Star'} interaction ${event.id}`} aria-pressed={!!event.starred} title={event.starred ? 'Remove star' : 'Star to protect from retention'} disabled={!!starringID} on:click={() => toggleStar(event)}>{event.starred ? '★' : '☆'}</button>
          {:else}
            <span class="event-star-display" aria-label={event.starred ? 'Starred interaction' : undefined} title={event.starred ? 'Protected from retention' : undefined}>{event.starred ? '★' : ''}</span>
          {/if}
          <button type="button" data-event-id={event.id} class:selected={selected?.id === event.id || detailLoadingID === event.id} class="event-row" aria-expanded={selected?.id === event.id || detailLoadingID === event.id} aria-controls={selected?.id === event.id || detailLoadingID === event.id ? `event-detail-${event.id}` : undefined} on:click={() => showEvent(event)} on:dblclick={() => showEvent(event, true)}>
            <span class="event-time"><time datetime={event.created_at}>{formatTimestamp(event.created_at, event.time_zone_abbr, timeZone)}</time></span>
            <span><span class="protocol {event.protocol}">{event.protocol}</span></span>
            <span class="mono event-host">{event.host}</span>
            <span class="mono event-remote"><span class="event-inline-label">Remote </span>{event.remote_addr}</span>
            <span class="event-matches">{#if event.matched_rules?.length}<span class="event-inline-label">Rules </span><span class="match-count">{event.matched_rules.length}</span> {event.matched_rules.join(', ')}{/if}</span>
          </button>
          </div>
        {:else}
          <div class="empty"><strong>{loading ? 'Loading interactions…' : activeFilters ? 'No matching interactions' : 'No interactions yet'}</strong><span>{loading ? 'Fetching recent activity.' : activeFilters ? 'Try clearing or changing the filters.' : `Send a request to ${zone.name} to see it here.`}</span>{#if !loading && activeFilters}<button type="button" class="text-button" on:click={clearFilters}>Clear filters</button>{/if}</div>
        {/each}
      </div>
      <div class="pager"><div class="pager-settings"><span>Page {history.length + 1}</span><div class="pager-setting"><span>Rows per page</span><Dropdown label="Rows per page" value={pageSize} on:change={changePageSize} compact options={pageSizes.map((size) => ({ value: size, label: String(size) }))} /></div></div><div><button type="button" disabled={!history.length || refreshing} on:click={latest}>Latest</button><button type="button" disabled={!history.length || refreshing} on:click={previous}>Previous</button><button type="button" disabled={!hasOlder || refreshing} on:click={older}>Older</button></div></div>
    </div>
    {#if selected || detailLoadingID}
      <section bind:this={detailPane} id={`event-detail-${selected?.id || detailLoadingID}`} class="event-detail-pane" aria-label="Interaction details">
        <div class="event-detail-head">
          <div><p class="eyebrow">Interaction #{selected?.id || detailLoadingID}</p><h2>{selected ? `${selected.protocol.toUpperCase()} ${selected.kind}` : 'Loading interaction…'}</h2></div>
          <div class="page-actions">{#if selected}<button type="button" on:click={() => showEvent(selected, true)}>Open dialog</button>{/if}<button type="button" class="quiet" on:click={closeDetails}>Close details</button></div>
        </div>
        <div class="event-detail-content">
          {#if selected}
            <EventDetail event={selected} rawText={requestText(selected)} {timeZone} />
          {:else}
            <div class="detail-empty">Loading interaction details…</div>
          {/if}
        </div>
      </section>
    {/if}
  </div>
</section>

<dialog bind:this={detailDialog} class="form-dialog event-dialog" aria-labelledby="event-detail-title" on:close={() => { popupOpen = false; }}>
  {#if selected && popupOpen}
    <div class="section-head"><div><p class="eyebrow">Interaction #{selected.id}</p><h2 id="event-detail-title">{selected.protocol.toUpperCase()} {selected.kind}</h2></div><button type="button" class="quiet" on:click={() => detailDialog.close()}>Close</button></div>
    {#if error}<div class="alert" role="alert">{error}</div>{/if}
    <EventDetail event={selected} rawText={requestText(selected)} {timeZone} />
  {/if}
</dialog>
