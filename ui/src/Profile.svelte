<script>
  import { tick } from 'svelte';
  import { request } from './api.js';
  import ConfirmDialog from './ConfirmDialog.svelte';
  import { passwordRequirements, validPassword } from './password.js';
  import { canonicalTimeZone, filterTimeZones, timeZoneOptions } from './timeZones.js';

  export let user;
  export let onUpdated;
  export let onLogout;

  let timeZones = timeZoneOptions(user.time_zone);
  let fullName = user.full_name;
  let timeZone = canonicalTimeZone(user.time_zone || '');
  let timeZoneSearch = '';
  let timeZoneOpen = false;
  let timeZoneTrigger;
  let timeZoneSearchInput;
  let currentPassword = '';
  let newPassword = '';
  let confirmPassword = '';
  let photoInput;
  let passwordDialog;
  let currentPasswordInput;
  let confirmDialog;
  let profileBusy = false;
  let photoBusy = false;
  let passwordBusy = false;
  let profileError = '';
  let photoError = '';
  let passwordError = '';
  let profileNotice = '';
  let photoNotice = '';
  let passwordNotice = '';

  $: initials = (user.full_name || user.username).split(/\s+/).slice(0, 2).map((part) => part[0]?.toUpperCase()).join('');
  $: matchingTimeZones = filterTimeZones(timeZones, timeZoneSearch);
  const defaultTimeZoneLabel = '(UTC+00:00) UTC (UTC) — default';
  $: showDefaultTimeZone = filterTimeZones([{ searchText: defaultTimeZoneLabel.toLowerCase(), abbreviations: ['utc'] }], timeZoneSearch).length > 0;
  $: selectedTimeZoneLabel = timeZones.find((zone) => zone.value === timeZone)?.label || defaultTimeZoneLabel;

  async function toggleTimeZonePicker() {
    if (profileBusy) return;
    timeZoneOpen = !timeZoneOpen;
    timeZoneSearch = '';
    if (timeZoneOpen) {
      timeZones = timeZoneOptions(timeZone);
      await tick();
      timeZoneSearchInput?.focus();
    }
  }

  function selectTimeZone(zone) {
    timeZone = zone;
    timeZoneSearch = '';
    timeZoneOpen = false;
    timeZoneTrigger?.focus();
  }

  function closeTimeZonePicker(event) {
    if (!event.currentTarget.contains(event.relatedTarget)) {
      timeZoneOpen = false;
      timeZoneSearch = '';
    }
  }

  function handleTimeZoneKeydown(event) {
    if (event.key === 'Enter' && event.target === timeZoneSearchInput) {
      // Searching must not submit the surrounding profile form.
      event.preventDefault();
    }
    if (event.key === 'Escape') {
      event.preventDefault();
      timeZoneOpen = false;
      timeZoneSearch = '';
      timeZoneTrigger?.focus();
    }
  }

  async function saveProfile(event) {
    event.preventDefault();
    if (profileBusy) return;
    timeZoneOpen = false;
    profileError = profileNotice = '';
    profileBusy = true;
    try {
      const updated = await request('/auth/profile', { method: 'PUT', body: JSON.stringify({ full_name: fullName, time_zone: timeZone }) });
      onUpdated(updated);
      fullName = updated.full_name;
      timeZone = canonicalTimeZone(updated.time_zone);
      profileNotice = 'Profile updated.';
    } catch (cause) { profileError = cause.message; }
    finally { profileBusy = false; }
  }

  async function uploadPhoto(event) {
    const file = event.currentTarget.files?.[0];
    if (!file) return;
    photoError = photoNotice = '';
    if (!['image/jpeg', 'image/png'].includes(file.type) || file.size > 2 * 1024 * 1024) {
      photoError = 'Choose a JPEG or PNG image no larger than 2 MiB.';
      photoInput.value = '';
      return;
    }
    photoBusy = true;
    try {
      onUpdated(await request('/auth/photo', { method: 'PUT', body: file, headers: { 'Content-Type': file.type } }));
      photoNotice = 'Profile photo updated.';
    } catch (cause) { photoError = cause.message; }
    finally { photoBusy = false; photoInput.value = ''; }
  }

  async function removePhoto() {
    if (photoBusy || !await confirmDialog.ask('Remove profile photo?', 'Your current profile photo will be removed. You can upload a new photo later.', 'Remove photo')) return;
    photoError = photoNotice = '';
    photoBusy = true;
    try {
      onUpdated(await request('/auth/photo', { method: 'DELETE' }));
      photoNotice = 'Profile photo removed.';
    } catch (cause) { photoError = cause.message; }
    finally { photoBusy = false; }
  }

  async function changePassword(event) {
    event.preventDefault();
    passwordError = passwordNotice = '';
    if (newPassword !== confirmPassword) {
      passwordError = 'New passwords do not match.';
      return;
    }
    if (!validPassword(newPassword)) {
      passwordError = 'New password must be ' + passwordRequirements + '.';
      return;
    }
    passwordBusy = true;
    try {
      await request('/auth/password', { method: 'PUT', body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }) });
      currentPassword = newPassword = confirmPassword = '';
      passwordNotice = 'Password changed. Other sessions have been signed out.';
    } catch (cause) { passwordError = cause.message; }
    finally { passwordBusy = false; }
  }

  async function openPasswordDialog() {
    passwordError = passwordNotice = '';
    passwordDialog.showModal();
    await tick();
    currentPasswordInput?.focus();
  }

  function closePasswordDialog() {
    if (passwordBusy) return;
    passwordDialog.close();
  }

  function resetPasswordDialog() {
    currentPassword = newPassword = confirmPassword = '';
    passwordError = passwordNotice = '';
  }
</script>

<ConfirmDialog bind:this={confirmDialog} />
<section class="page-heading"><div><p class="eyebrow">Account</p><h1>My profile</h1><p>Manage your details, photo, time zone, and password.</p></div><button type="button" on:click={onLogout}>Sign out</button></section>
<div class="profile-layout">
  <section class="panel profile-card">
    <h2>Profile details</h2>
    <div class="profile-photo-row">
      <div class="profile-avatar" aria-label="Profile photo">
        {#if user.has_photo}<img src={`/api/auth/photo?v=${user.photo_version}`} alt="" />{:else}<span>{initials}</span>{/if}
      </div>
      <div class="profile-photo-actions">
        <label for="profile-photo">Profile photo</label>
        <input bind:this={photoInput} id="profile-photo" type="file" accept="image/jpeg,image/png" disabled={photoBusy} on:change={uploadPhoto} />
        <p class="hint">JPEG or PNG, up to 2 MiB and 4 megapixels.</p>
        {#if user.has_photo}<button type="button" class="text-button" disabled={photoBusy} on:click={removePhoto}>Remove photo</button>{/if}
      </div>
    </div>
    {#if photoError}<div class="alert" role="alert">{photoError}</div>{/if}
    {#if photoNotice}<div class="success" role="status">{photoNotice}</div>{/if}
    {#if profileError}<div class="alert" role="alert">{profileError}</div>{/if}
    {#if profileNotice}<div class="success" role="status">{profileNotice}</div>{/if}
    <form on:submit={saveProfile} class="stacked-form">
      <label>Username<input type="text" value={user.username} readonly /></label>
      <p class="hint">An administrator can change your username.</p>
      <label>Full name<input type="text" maxlength="200" autocomplete="name" disabled={profileBusy} bind:value={fullName} /></label>
      <div class="time-zone-field" role="group" aria-labelledby="time-zone-label" on:focusout={closeTimeZonePicker}>
        <span class="field-label" id="time-zone-label">Time zone</span>
        <button bind:this={timeZoneTrigger} type="button" class="time-zone-trigger" aria-labelledby="time-zone-label time-zone-value" aria-expanded={timeZoneOpen} aria-controls="time-zone-options" disabled={profileBusy} on:click={toggleTimeZonePicker} on:keydown={handleTimeZoneKeydown}>
          <span id="time-zone-value">{selectedTimeZoneLabel}</span><span aria-hidden="true">⌄</span>
        </button>
        {#if timeZoneOpen}
          <div class="time-zone-picker" id="time-zone-options">
            <input bind:this={timeZoneSearchInput} type="search" aria-label="Search time zones" placeholder="Search city, time zone, or abbreviation" autocomplete="off" bind:value={timeZoneSearch} on:keydown={handleTimeZoneKeydown} />
            <div class="time-zone-options">
              {#if showDefaultTimeZone}<button type="button" class:selected={timeZone === ''} on:click={() => selectTimeZone('')} on:keydown={handleTimeZoneKeydown}>{defaultTimeZoneLabel}</button>{/if}
              {#each matchingTimeZones as zone (zone.value)}<button type="button" data-time-zone={zone.value} class:selected={timeZone === zone.value} on:click={() => selectTimeZone(zone.value)} on:keydown={handleTimeZoneKeydown}>{zone.label}</button>{/each}
              {#if !showDefaultTimeZone && !matchingTimeZones.length}<p>No matching time zones.</p>{/if}
            </div>
          </div>
        {/if}
      </div>
      <div class="form-actions">
        <button type="button" aria-haspopup="dialog" on:click={openPasswordDialog}>Change password</button>
        <button type="submit" class="primary" disabled={profileBusy}>{profileBusy ? 'Saving…' : 'Save profile'}</button>
      </div>
    </form>
  </section>
</div>

<dialog bind:this={passwordDialog} class="form-dialog password-dialog" aria-labelledby="change-password-title" on:cancel={(event) => { if (passwordBusy) event.preventDefault(); }} on:close={resetPasswordDialog}>
  <h2 id="change-password-title">Change password</h2>
  <p class="subtle">New password must be {passwordRequirements}. Other sessions will be signed out.</p>
  {#if passwordError}<div class="alert" role="alert">{passwordError}</div>{/if}
  {#if passwordNotice}
    <div class="success" role="status">{passwordNotice}</div>
    <div class="form-actions"><button type="button" on:click={closePasswordDialog}>Done</button></div>
  {:else}
    <form on:submit={changePassword} class="stacked-form">
      <label>Current password<input bind:this={currentPasswordInput} type="password" autocomplete="current-password" required disabled={passwordBusy} bind:value={currentPassword} /></label>
      <label>New password<input type="password" title={'New password must be ' + passwordRequirements + '.'} autocomplete="new-password" required disabled={passwordBusy} bind:value={newPassword} /></label>
      <label>Confirm new password<input type="password" autocomplete="new-password" required disabled={passwordBusy} bind:value={confirmPassword} /></label>
      <div class="form-actions">
        <button type="button" disabled={passwordBusy} on:click={closePasswordDialog}>Cancel</button>
        <button type="submit" class="primary" disabled={passwordBusy}>{passwordBusy ? 'Changing…' : 'Change password'}</button>
      </div>
    </form>
  {/if}
</dialog>
