try {
  if (localStorage.getItem('knock-theme') === 'dark') document.documentElement.dataset.theme = 'dark';
} catch (_) { /* Storage may be unavailable; use the light theme. */ }
