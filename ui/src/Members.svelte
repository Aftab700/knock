<script>
  import { onMount } from 'svelte';
  import { request } from './api.js';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import Dropdown from './Dropdown.svelte';
  import ZoneRoleGuide from './ZoneRoleGuide.svelte';
  import { zoneRoles, zoneRoleLabel } from './zoneRoles.js';

  export let zone;
  export let user;

  let members = [];
  let memberUsername = '';
  let memberRole = 'reader';
  let error = '';
  let notice = '';
  let busy = false;
  let confirmDialog;

  onMount(loadMembers);

  async function loadMembers() {
    try { members = await request('/zones/' + zone.id + '/members'); }
    catch (cause) { error = cause.message; }
  }

  async function addMember(event) {
    event.preventDefault();
    error = '';
    notice = '';
    if (memberUsername === user.username) {
      error = 'You cannot change your own zone access.';
      return;
    }
    busy = true;
    try {
      await request('/zones/' + zone.id + '/members', { method: 'POST', body: JSON.stringify({ username: memberUsername, role: memberRole }) });
      memberUsername = '';
      await loadMembers();
      notice = 'Member added.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }

  async function changeRole(member, event) {
    if (busy || member.user_id === user.id) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/zones/' + zone.id + '/members/' + member.user_id, { method: 'PUT', body: JSON.stringify({ role: event.detail.value }) });
      await loadMembers();
      notice = 'Member role updated.';
    } catch (cause) { error = cause.message; await loadMembers(); }
    finally { busy = false; }
  }

  async function changeServerPermission(member, permission, event) {
    if (busy || !user.is_administrator || member.user_id === user.id) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/users/' + member.user_id, { method: 'PUT', body: JSON.stringify({ [permission]: event.currentTarget.checked }) });
      await loadMembers();
      notice = 'Server permission updated.';
    } catch (cause) { error = cause.message; await loadMembers(); }
    finally { busy = false; }
  }

  async function removeMember(member) {
    if (busy || member.user_id === user.id || !await confirmDialog.ask('Remove zone member?', `Remove “${member.username}” from “${zone.name}”? Administrators retain access through their server role.`, 'Remove member')) return;
    error = '';
    notice = '';
    busy = true;
    try {
      await request('/zones/' + zone.id + '/members/' + member.user_id, { method: 'DELETE' });
      await loadMembers();
      notice = 'Member removed from zone.';
    } catch (cause) { error = cause.message; }
    finally { busy = false; }
  }
</script>

<ConfirmDialog bind:this={confirmDialog} />
<section class="page-heading"><div><p class="eyebrow">Zone permissions</p><h1>Members</h1><p>Add existing users to this zone and assign their roles.</p></div></section>
{#if error}<div class="alert" role="alert">{error}</div>{/if}
{#if notice}<div class="success" role="status">{notice}</div>{/if}

<section class="panel">
  <h2>Zone details</h2>
  <dl class="detail-grid"><div><dt>Hostname</dt><dd class="mono">{zone.name}</dd></div><div><dt>Base domain</dt><dd class="mono">{zone.apex}</dd></div><div><dt>Your role</dt><dd>{zoneRoleLabel(zone.role)}</dd></div></dl>
  <p class="subtle">DNS and HTTP capture nested names under this zone. The base-domain wildcard certificate covers the zone hostname; deeper names require clients to accept a hostname mismatch.</p>
</section>

<section class="panel">
  <div class="section-head"><div><h2>Zone members</h2></div></div>
  <ZoneRoleGuide />
  <p class="hint">You cannot change your own role or remove yourself from this zone.</p>
  {#if user.is_administrator}<p class="hint">Create zones allows creating zones under configured base domains. Manage rule templates allows adding, editing, and deleting shared templates for everyone. The server's single Administrator role cannot be assigned or revoked.</p>{/if}
  <div class="table-wrap"><table><thead><tr><th>User</th><th>Role</th>{#if user.is_administrator}<th>Server permissions</th>{/if}<th></th></tr></thead><tbody>
    {#each members as member (member.user_id)}<tr><td><span class="mono">{member.username}</span>{#if member.user_id === user.id}<span class="subtle"> (you)</span>{/if}{#if member.full_name}<br /><span class="subtle">{member.full_name}</span>{/if}</td><td><Dropdown label={'Role for ' + member.username} value={member.role} options={zoneRoles} disabled={busy || member.user_id === user.id} on:change={(event) => changeRole(member, event)} />{#if member.is_administrator}<p class="hint">Administrator access to every zone.</p>{/if}</td>
      {#if user.is_administrator}<td>
        <label class="checkbox"><input type="checkbox" aria-label={'Create zones for ' + member.username} checked={member.can_create_zones} disabled={busy || member.user_id === user.id} on:change={(event) => changeServerPermission(member, 'can_create_zones', event)} /><span>Create zones</span></label>
        <label class="checkbox"><input type="checkbox" aria-label={'Manage rule templates for ' + member.username} checked={member.can_manage_templates} disabled={busy || member.user_id === user.id} on:change={(event) => changeServerPermission(member, 'can_manage_templates', event)} /><span>Manage rule templates</span></label>
      </td>{/if}
      <td><button type="button" class="text-button danger" disabled={busy || member.user_id === user.id} on:click={() => removeMember(member)}>Remove</button></td></tr>
    {:else}<tr><td colspan={user.is_administrator ? 4 : 3} class="empty">No members assigned. Administrators retain access.</td></tr>{/each}
  </tbody></table></div>
  <form on:submit={addMember} class="inline-form"><label>Username<input type="text" pattern="[a-z0-9.\-]+" title="Use lowercase letters, numbers, dots, or hyphens." maxlength="64" autocapitalize="none" spellcheck="false" placeholder="teammate" required bind:value={memberUsername} /></label><label>Role<Dropdown label="Role" bind:value={memberRole} options={zoneRoles} /></label><button class="primary" disabled={busy || memberUsername === user.username}>Add member</button></form>
</section>
