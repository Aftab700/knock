<script>
  import { onMount } from 'svelte';
  import { request } from './api.js';
  import CopyButton from './CopyButton.svelte';
  import Events from './Events.svelte';
  import Rules from './Rules.svelte';
  import RuleGuide from './RuleGuide.svelte';
  import Templates from './Templates.svelte';
  import Members from './Members.svelte';
  import Users from './Users.svelte';
  import DomainsZones from './DomainsZones.svelte';
  import Profile from './Profile.svelte';
  import { defaultTimeZone } from './time.js';
  import { canManageMembers, canManageRules, zoneRoleLabel } from './zoneRoles.js';

  let ready = false;
  let user = null;
  let error = '';
  let loginUsername = '';
  let loginPassword = '';
  let busy = false;
  let domains = [];
  let zones = [];
  let selectedZoneID = 0;
  let zoneSearch = '';
  let zonePickerOpen = false;
  let page = 'activity';
  let tab = 'interactions';
  let darkTheme = document.documentElement.dataset.theme === 'dark';
  $: activeZone = zones.find((zone) => zone.id === selectedZoneID);
  $: normalizedZoneSearch = zoneSearch.trim().toLowerCase();
  $: filteredZones = zones.filter((zone) => zone.name.toLowerCase().includes(normalizedZoneSearch));

  onMount(() => { restoreSession(); });

  async function restoreSession() {
    try {
      user = await request('/auth/me');
      await loadZones();
    } catch (cause) {
      if (cause.status === 401) user = null;
      else error = cause.message;
    } finally {
      ready = true;
    }
  }

  async function loadZones(preferredID) {
    const [availableZones, availableDomains] = await Promise.all([
      request('/zones'), (user.is_administrator || user.can_create_zones) ? request('/domains') : Promise.resolve([])
    ]);
    zones = availableZones;
    domains = availableDomains;
    if (preferredID && zones.some((zone) => zone.id === preferredID)) {
      selectedZoneID = preferredID;
      tab = 'interactions';
      page = 'activity';
    }
    else if (!zones.some((zone) => zone.id === selectedZoneID)) selectedZoneID = zones[0]?.id || 0;
    if ((user.is_administrator || user.can_create_zones) && zones.length === 0) page = 'domains-zones';
    const role = zones.find((zone) => zone.id === selectedZoneID)?.role;
    if (tab === 'members' && !canManageMembers(role)) tab = 'interactions';
    if (tab === 'rules' && !canManageRules(role)) tab = 'interactions';
  }

  async function login(event) {
    event.preventDefault();
    error = '';
    busy = true;
    try {
      user = await request('/auth/login', {
        method: 'POST', body: JSON.stringify({ username: loginUsername, password: loginPassword })
      });
      loginPassword = '';
      await loadZones();
    } catch (cause) {
      error = cause.message;
    } finally {
      busy = false;
    }
  }

  async function logout() {
    try { await request('/auth/logout', { method: 'POST' }); }
    catch (cause) { error = cause.message; return; }
    user = null;
    zones = [];
    selectedZoneID = 0;
    tab = 'interactions';
    page = 'activity';
  }

  function openZone(zoneID) {
    page = 'activity';
    zonePickerOpen = false;
    if (selectedZoneID !== zoneID) {
      selectedZoneID = zoneID;
      tab = 'interactions';
    }
  }

  function openZoneRules(zoneID) {
    selectedZoneID = zoneID;
    tab = 'rules';
    page = 'activity';
    zonePickerOpen = false;
  }

  function toggleTheme() {
    darkTheme = !darkTheme;
    document.documentElement.dataset.theme = darkTheme ? 'dark' : 'light';
    try { localStorage.setItem('knock-theme', darkTheme ? 'dark' : 'light'); }
    catch (_) { /* Keep the current theme for this page if storage is unavailable. */ }
  }

</script>

<svelte:head>
  <title>{page === 'rule-guide' ? 'Rule guide · Knock' : 'Knock'}</title>
  <meta name="description" content={page === 'rule-guide' ? 'Learn to build and validate HTTP, DNS, and SMTP rules in Knock.' : 'Self-hosted out-of-band security testing dashboard'} />
</svelte:head>

{#if !ready}
  <main class="auth-shell"><button type="button" class="theme-switch auth-theme-switch" aria-label={darkTheme ? 'Switch to light theme' : 'Switch to dark theme'} on:click={toggleTheme}>{darkTheme ? '☀ Light' : '☾ Dark'}</button><div class="auth-card"><h1>Knock</h1><p>Connecting…</p></div></main>
{:else if !user}
  <main class="auth-shell">
    <button type="button" class="theme-switch auth-theme-switch" aria-label={darkTheme ? 'Switch to light theme' : 'Switch to dark theme'} on:click={toggleTheme}>{darkTheme ? '☀ Light' : '☾ Dark'}</button>
    <form class="auth-card" on:submit={login}>
      <h1>Knock</h1>
      {#if error}<div class="alert" role="alert">{error}</div>{/if}
      <label>Username <input type="text" pattern="[a-z0-9.\-]+" title="Use lowercase letters, numbers, dots, or hyphens." maxlength="64" autocapitalize="none" spellcheck="false" autocomplete="username" required bind:value={loginUsername} /></label>
      <label>Password <input type="password" title="Enter your account password." autocomplete="current-password" required bind:value={loginPassword} /></label>
      <button type="submit" class="primary" disabled={busy}>{busy ? 'Signing in…' : 'Sign in'}</button>
    </form>
  </main>
{:else}
  <div class="app-shell">
    <header class="topbar">
      <div class="brand"><span class="brand-mark" aria-hidden="true">◎</span><span>Knock</span></div>
      <nav class="top-nav" aria-label="Main navigation">
        <button type="button" class:active={page === 'activity'} aria-current={page === 'activity' ? 'page' : undefined} on:click={() => page = 'activity'}>Activity</button>
        <button type="button" class:active={page === 'rule-templates'} aria-current={page === 'rule-templates' ? 'page' : undefined} on:click={() => page = 'rule-templates'}>Rule templates</button>
        {#if user.is_administrator}
          <button type="button" class:active={page === 'users'} aria-current={page === 'users' ? 'page' : undefined} on:click={() => page = 'users'}>Users</button>
        {/if}
        {#if user.is_administrator || user.can_create_zones}
          <button type="button" class:active={page === 'domains-zones'} aria-current={page === 'domains-zones' ? 'page' : undefined} on:click={() => page = 'domains-zones'}>Domains &amp; zones</button>
        {/if}
      </nav>
      <div class="topbar-right">
        <button type="button" class="theme-switch" aria-label={darkTheme ? 'Switch to light theme' : 'Switch to dark theme'} on:click={toggleTheme}>{darkTheme ? '☀ Light' : '☾ Dark'}</button>
        <button type="button" class="profile-trigger" class:active={page === 'profile'} aria-label="Open my profile" aria-current={page === 'profile' ? 'page' : undefined} on:click={() => page = 'profile'}>
          <span class="topbar-avatar">{#if user.has_photo}<img src={`/api/auth/photo?v=${user.photo_version}`} alt="" />{:else}{(user.full_name || user.username).slice(0, 1).toUpperCase()}{/if}</span>
          <span class="user-identity">{user.full_name || user.username}</span>
        </button>
      </div>
    </header>
    <div class="workspace" class:without-sidebar={page !== 'activity'}>
      {#if page === 'activity'}<aside class="sidebar">
        <button type="button" class="mobile-zone-toggle" aria-expanded={zonePickerOpen} aria-controls="zone-picker-list" on:click={() => zonePickerOpen = !zonePickerOpen}><span>Zones · {activeZone?.name || 'Select a zone'}</span><span aria-hidden="true">{zonePickerOpen ? '⌃' : '⌄'}</span></button>
        <div id="zone-picker-list" class="sidebar-body" class:open={zonePickerOpen}>
          <div class="sidebar-heading"><span>Your zones</span><span class="zone-count">{zones.length}</span></div>
          <label class="sidebar-search">Search zones<input type="search" placeholder="Search zones" autocomplete="off" bind:value={zoneSearch} /></label>
          <nav class="zone-list" aria-label="Zones">
            {#each filteredZones as zone (zone.id)}
              <div class:selected={page === 'activity' && selectedZoneID === zone.id} class="zone-group">
                <button type="button" class="zone-trigger" aria-current={page === 'activity' && selectedZoneID === zone.id ? 'page' : undefined} on:click={() => openZone(zone.id)}>
                  <span class="zone-name">{zone.name}</span>
                  <span class="zone-role">{zoneRoleLabel(zone.role)}</span>
                </button>
              </div>
            {:else}
              <p class="sidebar-empty">{zones.length ? 'No zones match your search.' : 'No zones available.'}</p>
            {/each}
          </nav>
        </div>
      </aside>{/if}
      <main class="content" class:zone-content={page === 'activity'}>
        {#if error}<div class="alert" role="alert">{error}</div>{/if}
        {#if page === 'users' && user.is_administrator}
          <Users {zones} {user} onUserUpdated={(updated) => { if (updated.id === user.id) user = updated; }} />
        {:else if page === 'domains-zones' && (user.is_administrator || user.can_create_zones)}
          <DomainsZones {zones} {domains} isAdministrator={user.is_administrator} onZonesChanged={loadZones} onOpenZone={(zoneID) => openZone(zoneID)} />
        {:else if page === 'profile'}
          <Profile {user} onUpdated={(updated) => user = updated} onLogout={logout} />
        {:else if page === 'rule-templates'}
          <Templates {zones} canManageTemplates={user.is_administrator || user.can_manage_templates} onOpenRules={openZoneRules} />
        {:else if page === 'rule-guide'}
          <RuleGuide zone={activeZone} onBack={() => { page = 'activity'; tab = 'rules'; }} />
        {:else if activeZone}
          <div class="zone-window">
            <div class="zone-window-heading">
              <div class="zone-name-copy"><div class="zone-window-name mono">{activeZone.name}</div><CopyButton value={activeZone.name} label="Copy hostname" feedback="Hostname copied" iconOnly /></div>
              <div class="zone-heading-actions"><span class="role-pill">{zoneRoleLabel(activeZone.role)}</span></div>
            </div>
            <nav class="zone-page-tabs" aria-label="{activeZone.name} sections">
              <button type="button" class:active={tab === 'interactions'} aria-current={tab === 'interactions' ? 'page' : undefined} on:click={() => tab = 'interactions'}>Interactions</button>
              {#if canManageRules(activeZone.role)}<button type="button" class:active={tab === 'rules'} aria-current={tab === 'rules' ? 'page' : undefined} on:click={() => tab = 'rules'}>Rules</button>{/if}
              {#if canManageMembers(activeZone.role)}<button type="button" class:active={tab === 'members'} aria-current={tab === 'members' ? 'page' : undefined} on:click={() => tab = 'members'}>Members</button>{/if}
            </nav>
            <div class="zone-window-body">
              {#key activeZone.id}
                {#if tab === 'interactions'}<Events zone={activeZone} timeZone={user.time_zone || defaultTimeZone} />{/if}
                {#if tab === 'rules' && canManageRules(activeZone.role)}<Rules zone={activeZone} onShowTemplates={() => page = 'rule-templates'} onShowGuide={() => page = 'rule-guide'} />{/if}
                {#if tab === 'members' && canManageMembers(activeZone.role)}<Members zone={activeZone} {user} />{/if}
              {/key}
            </div>
          </div>
        {:else}
          <section class="panel empty-state">
            {#if user.is_administrator || user.can_create_zones}
              <p class="eyebrow">Getting started</p><h1>No zones yet</h1><p>{user.is_administrator ? 'Add a base domain, then create a zone to start capturing interactions.' : 'Create a zone under a configured domain to start capturing interactions.'}</p>
              <button type="button" class="primary" on:click={() => page = 'domains-zones'}>Open Domains &amp; zones</button>
            {:else}
              <h1>No zone access</h1><p>Ask an administrator or a zone manager to grant you access.</p>
            {/if}
          </section>
        {/if}
      </main>
    </div>
  </div>
{/if}
