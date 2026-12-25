function copyWithSelection(value) {
  const input = document.createElement('textarea');
  const previousFocus = document.activeElement;
  const selection = document.getSelection();
  const ranges = selection ? Array.from({ length: selection.rangeCount }, (_, index) => selection.getRangeAt(index).cloneRange()) : [];
  input.value = value;
  input.readOnly = true;
  input.setAttribute('aria-hidden', 'true');
  Object.assign(input.style, { position: 'fixed', top: '0', left: '0', width: '1px', height: '1px', opacity: '0' });
  // A modal dialog makes the rest of the page inert, so keep the temporary
  // field inside the dialog when copying from its controls.
  (previousFocus?.closest?.('dialog[open]') || document.body).appendChild(input);
  try {
    input.focus({ preventScroll: true });
    input.select();
    input.setSelectionRange(0, value.length);
    return document.execCommand('copy');
  } finally {
    input.remove();
    if (selection) {
      selection.removeAllRanges();
      for (const range of ranges) selection.addRange(range);
    }
    if (previousFocus instanceof HTMLElement) previousFocus.focus({ preventScroll: true });
  }
}

export async function copyToClipboard(value) {
  const text = String(value);
  try {
    if (copyWithSelection(text)) return;
  } catch {
    // Use the Clipboard API below when the selection command is unavailable.
  }
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  throw new Error('Copy is unavailable in this browser. Select the text and copy it manually.');
}
