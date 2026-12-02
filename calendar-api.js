const calendarAPI = (() => {
  const enabled = document.querySelector('meta[name="jospat-calendar-api"]')?.content === 'on';
  let range = '';
  let data = null;
  let status = 'loading';
  let loading;

  function reset() {
    loading?.abort();
    range = '';
    data = null;
    status = 'loading';
  }

  async function request(path, options) {
    const response = await fetch(path, {credentials:'same-origin', ...options});
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      throw Object.assign(new Error('Calendar API request failed'), {status:response.status, code:body.error});
    }
    return response.status === 204 ? null : response.json();
  }

  async function load(query, controller) {
    try {
      const options = {signal:controller.signal};
      const [events, planner, steps] = await Promise.all([
        request('/api/events?' + query, options),
        request('/api/tasks?' + query, options),
        request('/api/goal-steps?' + query, options)
      ]);
      if (controller.signal.aborted) return;
      data = {events, tasks:planner.tasks, steps};
    } catch (error) {
      if (controller.signal.aborted) return;
      status = error.status === 401 ? 'login' : 'error';
    }
    if (screen === 'calendar') render();
  }

  function month(from, to) {
    const query = new URLSearchParams({from, to}).toString();
    if (query !== range) {
      reset();
      range = query;
      loading = new AbortController();
      void load(query, loading);
    }
    return data;
  }

  function panel() {
    if (status === 'login') {
      return `<section class="panel calendar-api-panel" aria-labelledby="calendar-login-title">
        <h2 id="calendar-login-title">Вход в календарь</h2>
        <form data-calendar-api-login>
          <label>Электронная почта<input name="email" type="email" autocomplete="username" required></label>
          <label>Пароль<input name="password" type="password" autocomplete="current-password" required></label>
          <button class="primary" type="submit">Войти</button>
          <p role="status"></p>
        </form>
      </section>`;
    }
    if (status === 'error') {
      return `<section class="panel calendar-api-panel">
        <p role="alert">Не удалось загрузить календарь.</p>
        <button type="button" data-calendar-api-retry>Повторить</button>
      </section>`;
    }
    return '<p class="panel calendar-api-panel" role="status">Загрузка календаря…</p>';
  }

  if (enabled) {
    document.addEventListener('submit', async event => {
      const form = event.target;
      if (!form.matches('[data-calendar-api-login]')) return;
      event.preventDefault();
      const submit = form.querySelector('button[type="submit"]');
      const message = form.querySelector('[role="status"]');
      if (submit.disabled) return;
      submit.disabled = true;
      message.textContent = 'Вход…';
      try {
        await request('/api/auth/login', {
          method:'POST',
          headers:{'Content-Type':'application/json'},
          body:JSON.stringify(Object.fromEntries(new FormData(form)))
        });
        reset();
        if (screen === 'calendar') render();
      } catch (error) {
        submit.disabled = false;
        if (error.code === 'email_not_verified') message.textContent = 'Сначала подтверди электронную почту.';
        else if (error.status === 400 || error.status === 401) message.textContent = 'Проверь почту и пароль.';
        else if (error.status === 429) message.textContent = 'Слишком много попыток. Попробуй позже.';
        else message.textContent = 'Не удалось войти. Попробуй ещё раз.';
      }
    });
    document.addEventListener('click', event => {
      if (event.target.closest('[data-calendar-api-retry]')) {
        reset();
        render();
      }
    });
  }

  return {enabled, month, panel, reset};
})();
