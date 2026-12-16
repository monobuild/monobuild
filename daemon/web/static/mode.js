// Dark mode: follows the system setting until the toggle stores a choice.
(function () {
  const root = document.documentElement;
  const apply = (mode) => {
    root.dataset.mode = mode;
    const toggle = document.getElementById('mode-toggle');
    if (toggle) {
      toggle.setAttribute('aria-pressed', String(mode === 'dark'));
      toggle.textContent = mode === 'dark' ? 'Light mode' : 'Dark mode';
    }
  };
  apply(localStorage.getItem('mode') || (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'));
  document.addEventListener('DOMContentLoaded', () => apply(root.dataset.mode));
  document.addEventListener('htmx:afterSettle', () => apply(root.dataset.mode));
  document.addEventListener('click', (event) => {
    if (event.target.closest('#mode-toggle')) {
      const mode = root.dataset.mode === 'dark' ? 'light' : 'dark';
      localStorage.setItem('mode', mode);
      apply(mode);
    }
  });
})();
