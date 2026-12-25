// Preserve captured bytes in storage and clipboard output. Make nonprinting
// control and bidi characters visible when displaying untrusted payload text.
// Svelte text interpolation supplies HTML escaping; this is display formatting.
export function displayPayload(value) {
  return String(value ?? '').replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f\u200b-\u200f\u202a-\u202e\u2060-\u206f\ufeff]/gu,
    (character) => `\\u${character.charCodeAt(0).toString(16).padStart(4, '0')}`);
}
