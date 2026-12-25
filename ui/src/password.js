export const passwordRequirements = '12 to 72 bytes and include at least one uppercase letter, one lowercase letter, and one special character';

export function validPassword(password) {
  const bytes = new TextEncoder().encode(password).length;
  return bytes >= 12 && bytes <= 72 && /\p{Lu}/u.test(password) && /\p{Ll}/u.test(password) && /[\p{P}\p{S}]/u.test(password);
}
