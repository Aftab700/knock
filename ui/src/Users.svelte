<script>
  import { onMount } from 'svelte';
  import { request } from './api.js';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import CopyButton from './CopyButton.svelte';
  import Dropdown from './Dropdown.svelte';
  import ZoneRoleGuide from './ZoneRoleGuide.svelte';
  import { zoneRoles } from './zoneRoles.js';
  import { generatePassword } from './random.js';
  import { passwordRequirements, validPassword } from './password.js';

  export let zones;
  export let user;
  export let onUserUpdated;

  let users = [];
  let memberships = [];
  let selectedUserID = 0;
  let activeTab = 'permissions';
  let userSearch = '';
  let zoneSearch = '';
  let newUsername = '';
  let newFullName = '';
  let newUserPassword = '';
  let showNewUserPassword = false;
  let createUserDialog;
  let confirmDialog;
  let newUsernameInput;
  let profileFullName = '';
  let profileUsername = '';
  let selectedZoneID = 0;
  let memberRole = 'reader';
  let error = '';
  let createError = '';
  let notice = '';
  let busy = false;

  $: normalizedUserSearch = userSearch.trim().toLowerCase();
  $: normalizedZoneSearch = zoneSearch.trim().toLowerCase();
  $: membershipCountByUser = memberships.reduce((counts, member) => counts.set(member.user_id, (counts.get(member.user_id) || 0) + 1), new Map());
  $: zoneNames = new Map(zones.map((zone) => [zone.id, zone.name]));
  $: selectedUser = users.find((listed) => listed.id === selectedUserID);
  $: isSelf = selectedUserID === user.id;
  $: filteredUsers = users.filter((listed) => listed.username.toLowerCase().includes(normalizedUserSearch) || listed.full_name.toLowerCase().includes(normalizedUserSearch));
  $: assigned = memberships.filter((member) => member.user_id === selectedUserID);
  $: assignedZoneIDs = new Set(assigned.map((member) => member.zone_id));
  $: availableZones = zones.filter((zone) => !assignedZoneIDs.has(zone.id));
  $: matchingAssigned = assigned.filter((member) => (zoneNames.get(member.zone_id) || 'Zone #' + member.zone_id).toLowerCase().includes(normalizedZoneSearch));
  $: matchingAvailableZones = availableZones.filter((zone) => zone.name.toLowerCase().includes(normalizedZoneSearch));
  $: if (!matchingAvailableZones.some((zone) => zone.id === selectedZoneID)) selectedZoneID = matchingAvailableZones[0]?.id || 0;

  onMount(loadData);

  function openCreateUser() {
    if (busy) return;
    error = '';
    notice = '';
    createError = '';
    createUserDialog.showModal();
    newUsernameInput?.focus();
  }

  function closeCreateUser() { createUserDialog.close(); }

  function fillRandomPassword() {
    try {
      newUserPassword = generatePassword();
      showNewUserPassword = true;
      createError = '';
    } catch {
      createError = 'Could not generate a password. Please enter one manually.';
    }
  }

  function selectUser(listed, tab = 'permissions') {
    selectedUserID = listed.id;
    profileFullName = listed.full_name;
    profileUsername = listed.username;
    activeTab = tab;
    zoneSearch = '';
    error = '';
    notice = '';
  }

  async function loadData() {
    try {
      [users, memberships] = await Promise.all([request('/users'), request('/memberships')]);
      if (!users.some((listed) => listed.id === selectedUserID)) {
        if (users.length) selectUser(users[0]);
        else selectedUserID = 0;
      }
    } catch (cause) { error = cause.message; }
  }

  async function createUser(event) {
    event.preventDefault();
    createError = '';
    notice = '';
    if (!validPassword(newUserPassword)) {
      createError = 'Password must be ' + passwordRequirements + '.';
      return;
    }
    busy = true;
    try {
      const created = await request('/users', { method: 'POST', body: JSON.stringify({ username: newUsername, full_name: newFullName, password: newUserPassword }) });
      newUsername = '';
      newFullName = '';
      newUserPassword = '';
      showNewUserPassword = false;
      await loadData();
      userSearch = '';
      selectUser(created, 'permissions');
      closeCreateUser();
      notice = 'User created. Assign zone roles below.';
    } catch (cause) { createError = cause.message; }
    finally { busy = false; }
  }

  async function saveProfile(event) {
    event.preventDefault();
    if (!selectedUser) return;
    error = '';
    notice = '';
    busy = true;
    try {
      const updated = await request('/users/' + selectedUser.id, { method: 'PUT', body: JSON.stringify({ full_name: profileFullName, username: profileUsername }) });
      onUserUpdated(updated);
      await loadData();
      profileFullName = updated.full_name;
      profileUsername = updated.username;
      notice = 'Profile updated.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  async function changeServerPermission(permission, event) {
    if (!selectedUser || isSelf || busy) return;
    error = '';
    notice = '';
    busy = true;
    try {
      const updated = await request('/users/' + selectedUser.id, { method: 'PUT', body: JSON.stringify({ [permission]: event.currentTarget.checked }) });
      onUserUpdated(updated);
      await loadData();
      notice = 'Server permission updated.';
    } catch (cause) { error = cause.message; await loadData(); }
    finally { busy = false; }
  }

  async function deleteUser() {
    if (!selectedUser || selectedUser.is_administrator || busy) return;
    const userID = selectedUser.id;
    if (!await confirmDialog.ask('Delete user?', `Delete “${selectedUser.username}” and remove all their zone access? This cannot be undone.`, 'Delete user')) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/users/' + userID, { method: 'DELETE' });
      await loadData();
      notice = 'User deleted.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  async function addMembership(event) {
    event.preventDefault();
    if (!selectedUser || isSelf || busy || !selectedZoneID) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/zones/' + selectedZoneID + '/members', { method: 'POST', body: JSON.stringify({ username: selectedUser.username, role: memberRole }) });
      zoneSearch = '';
      await loadData();
      notice = 'Zone role assigned.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  async function changeRole(member, event) {
    if (isSelf || busy) return;
    const role = event.detail.value;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/zones/' + member.zone_id + '/members/' + member.user_id, { method: 'PUT', body: JSON.stringify({ role }) });
      await loadData();
      notice = 'Zone role updated.';
    } catch (cause) { error = cause.message; await loadData(); }
    finally { busy = false; }
  }

  async function removeMembership(member) {
    if (!selectedUser || isSelf || busy) return;
    if (!await confirmDialog.ask('Remove zone membership?', `“${selectedUser.username}” will immediately lose access to “${zoneName(member.zone_id)}”. You can assign access again later.`, 'Remove member')) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/zones/' + member.zone_id + '/members/' + member.user_id, { method: 'DELETE' });
      await loadData();
      notice = 'Zone membership removed.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  function zoneName(zoneID) { return zoneNames.get(zoneID) || 'Zone #' + zoneID; }
</script>

<ConfirmDialog bind:this={confirmDialog} />
<section class="page-heading"><div><p class="eyebrow">Administration</p><h1>Users</h1><p>Select a user to update their profile, server permissions, and zone memberships.</p></div><button type="button" class="primary" aria-haspopup="dialog" disabled={busy} on:click={openCreateUser}>Create user</button></section>
{#if error}<div class="alert" role="alert">{error}</div>{/if}
{#if notice}<div class="success" role="status">{notice}</div>{/if}
<dialog bind:this={createUserDialog} class="form-dialog" aria-labelledby="create-user-title" on:cancel={(event) => { if (busy) event.preventDefault(); }} on:close={() => { createError = ''; newUserPassword = ''; showNewUserPassword = false; }}>
  <h2 id="create-user-title">Create user</h2>
  {#if createError}<div class="alert" role="alert">{createError}</div>{/if}
  <form on:submit={createUser} class="stacked-form">
    <label>Username<input type="text" pattern="[a-z0-9.\-]+" maxlength="64" autocapitalize="none" spellcheck="false" autocomplete="off" required bind:value={newUsername} bind:this={newUsernameInput} /></label>
    <p class="hint">Use lowercase letters, numbers, periods, and hyphens.</p>
    <label>Full name<input type="text" maxlength="200" autocomplete="name" bind:value={newFullName} /></label>
    <label>Initial password
      <span class="password-input-wrap">
        <input type={showNewUserPassword ? 'text' : 'password'} maxlength="72" autocomplete="new-password" required bind:value={newUserPassword} />
        <span class="password-input-actions">
          <CopyButton value={newUserPassword} label="Copy password" feedback="Password copied" iconOnly disabled={!newUserPassword} />
          <button type="button" class="password-icon-button" aria-label={showNewUserPassword ? 'Hide password' : 'Show password'} title={showNewUserPassword ? 'Hide password' : 'Show password'} on:click={() => showNewUserPassword = !showNewUserPassword}>
            {#if showNewUserPassword}<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 3l18 18M10.6 10.6a2 2 0 0 0 2.8 2.8"/><path d="M9.9 5.2A11.7 11.7 0 0 1 12 5c5.5 0 9 7 9 7a15 15 0 0 1-3.1 3.8M6.2 6.2C3.9 7.8 3 12 3 12s3.5 7 9 7a10 10 0 0 0 3-.5"/></svg>{:else}<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12s3.5-7 9-7 9 7 9 7-3.5 7-9 7-9-7-9-7Z"/><circle cx="12" cy="12" r="2.5"/></svg>{/if}
          </button>
        </span>
      </span>
    </label>
    <p class="hint">Password must be {passwordRequirements}.</p>
    <div class="generator-actions"><button type="button" class="generate-password-button" disabled={busy} on:click={fillRandomPassword}>Generate password<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 7v5h-5M4 17v-5h5"/><path d="M5.6 9a7 7 0 0 1 11.7-2L20 12M4 12l2.7 5a7 7 0 0 0 11.7-2"/></svg></button></div>
    <p class="hint">Save a generated password before creating the user; it cannot be viewed afterward.</p>
    <div class="form-actions"><button type="button" disabled={busy} on:click={closeCreateUser}>Cancel</button><button class="primary" disabled={busy}>Create user</button></div>
  </form>
</dialog>

<div class="user-management-layout">
  <div class="user-management-list">
    <section class="panel">
      <div class="section-head"><h2>Users</h2><span class="list-count">{users.length}</span></div>
      <label>Search users<input type="search" placeholder="Name or username" autocomplete="off" bind:value={userSearch} /></label>
      <div class="user-list" aria-label="Users">
        {#each filteredUsers as listed (listed.id)}
          <button type="button" class="user-list-item" class:selected={selectedUserID === listed.id} aria-current={selectedUserID === listed.id ? 'true' : undefined} disabled={busy} on:click={() => selectUser(listed)}>
            <span class="user-list-name">{listed.full_name || listed.username}</span>
            <span class="user-list-meta">{listed.username}{listed.is_administrator ? ' · Administrator' : ' · ' + (membershipCountByUser.get(listed.id) || 0) + ' zones'}</span>
          </button>
        {:else}
          <p class="empty-block">{users.length ? 'No users match your search.' : 'No users found.'}</p>
        {/each}
      </div>
    </section>
  </div>

  <section class="panel user-detail">
    {#if selectedUser}
      <div class="user-detail-heading">
        <div><p class="eyebrow">Selected user</p><h2>{selectedUser.full_name || selectedUser.username}</h2><p class="mono subtle">{selectedUser.username}</p></div>
        {#if selectedUser.is_administrator}<span class="role-pill">Administrator</span>{/if}
      </div>
      <nav class="detail-tabs" aria-label="User settings">
        <button type="button" class:active={activeTab === 'profile'} aria-current={activeTab === 'profile' ? 'page' : undefined} disabled={busy} on:click={() => activeTab = 'profile'}>Profile</button>
        <button type="button" class:active={activeTab === 'permissions'} aria-current={activeTab === 'permissions' ? 'page' : undefined} disabled={busy} on:click={() => activeTab = 'permissions'}>Permissions</button>
      </nav>
      {#if activeTab === 'profile'}
        <div class="user-detail-body">
          <h3>Profile details</h3>
          <form on:submit={saveProfile} class="stacked-form">
            <label>Username<input type="text" pattern="[a-z0-9.\-]+" title="Use 1 to 64 lowercase letters, numbers, dots, or hyphens." maxlength="64" autocapitalize="none" spellcheck="false" required disabled={busy} bind:value={profileUsername} /></label>
            <label>Full name<input maxlength="200" disabled={busy} bind:value={profileFullName} /></label>
            <div class="form-actions"><button class="primary" disabled={busy}>Save profile</button></div>
          </form>
          {#if !selectedUser.is_administrator}
            <div class="divider"></div>
            <button type="button" class="danger-button" disabled={busy} on:click={deleteUser}>Delete user</button>
          {/if}
        </div>
      {:else}
        <div class="user-detail-body">
          <h3>Server permissions</h3>
          {#if isSelf}<p class="hint">You cannot change your own roles or server permissions.</p>{/if}
          <p class="hint">The server has one Administrator, created during initial setup. This role cannot be assigned or revoked.</p>
          <label class="checkbox"><input type="checkbox" aria-label="Create zones" checked={selectedUser.can_create_zones} disabled={busy || isSelf} on:change={(event) => changeServerPermission('can_create_zones', event)} /><span>Create zones</span></label>
          <p class="hint">Allows zone creation under configured domains and assigns the Zone manager role in each new zone. Zone deletion and domain management require an administrator. Other zones require membership.</p>
          <label class="checkbox"><input type="checkbox" aria-label="Manage rule templates" checked={selectedUser.can_manage_templates} disabled={busy || isSelf} on:change={(event) => changeServerPermission('can_manage_templates', event)} /><span>Manage rule templates</span></label>
          <p class="hint">Allows adding, editing, and deleting shared rule templates for everyone. Importing templates requires Rule manager access in the destination zone.</p>
          {#if selectedUser.is_administrator}
            <p>The Administrator has access to every zone without individual role assignments.</p>
          {:else}
            <div class="divider"></div>
            <h3>Zone roles</h3>
            <ZoneRoleGuide />
            <label>Search zones<input type="search" placeholder="Zone name" autocomplete="off" bind:value={zoneSearch} /></label>
            <div class="table-wrap"><table><thead><tr><th>Zone</th><th>Role</th><th></th></tr></thead><tbody>
              {#each matchingAssigned as member (member.zone_id)}
                <tr><td class="mono">{zoneName(member.zone_id)}</td><td><Dropdown label={'Role in ' + zoneName(member.zone_id)} value={member.role} options={zoneRoles} disabled={busy || isSelf} on:change={(event) => changeRole(member, event)} /></td><td><button type="button" class="text-button danger" disabled={busy || isSelf} on:click={() => removeMembership(member)}>Remove</button></td></tr>
              {:else}<tr><td colspan="3" class="empty">{assigned.length ? 'No assigned zones match your search.' : 'This user has no zone access.'}</td></tr>{/each}
            </tbody></table></div>
            <div class="divider"></div>
            <h3>Add zone membership</h3>
            {#if matchingAvailableZones.length}
              <form on:submit={addMembership} class="inline-form">
                <label>Zone<Dropdown label="Zone" bind:value={selectedZoneID} options={matchingAvailableZones.map((zone) => ({ value: zone.id, label: zone.name }))} /></label>
                <label>Role<Dropdown label="Role" bind:value={memberRole} options={zoneRoles} /></label>
                <button class="primary" disabled={busy || isSelf || !selectedZoneID}>Add member</button>
              </form>
            {:else}
              <p class="subtle">{availableZones.length ? 'No available zones match your search.' : 'This user has a role in every zone.'}</p>
            {/if}
          {/if}
        </div>
      {/if}
    {:else}
      <p class="empty-block">Select a user to manage their profile, server permissions, and zone memberships.</p>
    {/if}
  </section>
</div>
