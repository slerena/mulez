const form = document.getElementById('login-form');
const user = document.getElementById('username');
const pass = document.getElementById('password');
const error = document.getElementById('error');
const submit = document.getElementById('submit');
const show = document.getElementById('show');
const theme = document.getElementById('theme');
const themeIcon = document.getElementById('theme-icon');

function applyTheme(value) {
  const root = document.documentElement;
  if (value === 'auto') {
    value = window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  root.dataset.theme = value;
  themeIcon.textContent = value === 'light' ? '☀' : '☾';
  try { localStorage.setItem('mulez-login-theme', value); } catch (_) {}
}

try {
  applyTheme(localStorage.getItem('mulez-login-theme') || 'dark');
} catch (_) {
  applyTheme('dark');
}

theme.addEventListener('click', () => {
  applyTheme(document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark');
});

show.addEventListener('click', () => {
  const visible = pass.type === 'text';
  pass.type = visible ? 'password' : 'text';
  show.textContent = visible ? 'Ver' : 'Ocultar';
  pass.focus();
});

form.addEventListener('submit', async (event) => {
  event.preventDefault();
  error.textContent = '';
  const username = user.value.trim();
  const password = pass.value;
  if (!username || !password) {
    error.textContent = 'Escribe tu usuario y tu contraseña.';
    return;
  }
  submit.disabled = true;
  submit.textContent = 'Entrando…';
  try {
    const res = await fetch('/api/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      error.textContent = data.error || 'No se pudo iniciar sesión.';
      pass.select();
      return;
    }
    const next = new URLSearchParams(location.search).get('next') || '/';
    location.assign(next.startsWith('/') && !next.startsWith('//') ? next : '/');
  } catch (err) {
    error.textContent = 'No se pudo conectar con el daemon.';
  } finally {
    submit.disabled = false;
    submit.textContent = 'Entrar';
  }
});
