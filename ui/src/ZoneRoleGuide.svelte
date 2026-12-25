<script>
  import { zoneRoles } from './zoneRoles.js';
</script>

<div class="role-guide" aria-label="Zone role permissions">
  {#each zoneRoles as role (role.value)}
    <div><strong>{role.label}</strong> — {role.description}</div>
  {/each}
</div>
