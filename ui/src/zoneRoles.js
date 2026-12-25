export const zoneRoles = [
  { value: 'reader', label: 'Reader', description: 'View interactions and rule matches.' },
  { value: 'rule_manager', label: 'Rule manager', description: 'Reader permissions, plus create, edit, and delete rules and import rule templates.' },
  { value: 'zone_manager', label: 'Zone manager', description: 'Rule manager permissions, plus star and delete interactions, add and remove zone members, and change their roles. Zone deletion requires an administrator.' }
];

export function zoneRoleLabel(role) {
  if (role === 'administrator') return 'Administrator';
  return zoneRoles.find((entry) => entry.value === role)?.label || 'No access';
}

export function canManageRules(role) {
  return role === 'rule_manager' || role === 'zone_manager' || role === 'administrator';
}

function hasZoneManagerAccess(role) {
  return role === 'zone_manager' || role === 'administrator';
}

export { hasZoneManagerAccess as canManageMembers, hasZoneManagerAccess as canDeleteInteractions };
