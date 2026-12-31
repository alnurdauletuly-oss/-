const workspaceAPI = (() => {
  const enabled = document.querySelector('meta[name="jospat-workspace-api"]')?.content === 'on';
  let account, tag, queued, saving, timer, problem, draftKey;
  let importing = false;
  let phase = 'loading';
  const fromLanding = new URLSearchParams(location.search).get('entry') === 'landing';
  let authMode = fromLanding ? 'register' : 'login';
  let suggestedEmail = '';
  const manualTasks = new Set();
  let googleAvailable = false;
  let googleMessage = '';
  const googleMessages = {
    linked:'Google подключён. Теперь можно входить этим способом.',
    link_required:'Аккаунт с этой почтой уже есть. Войди по паролю и выбери «Привязать Google» в меню «Копия».',
    link_conflict:'Используй подтверждённый Google-аккаунт с той же почтой. Он должен быть свободен от другой привязки.',
    verify_email:'Сначала создай и подтверди аккаунт JOSPAT по email. Затем войди по паролю и привяжи Google.',
    cancelled:'Вход через Google отменён.',
    failed:'Не удалось войти через Google. Попробуй ещё раз.'
  };

  function normalize(data) {
    return {notes:[], maps:[], habits:[], tasks:[], events:[], goals:[], journal:{}, ...data};
  }

  async function request(path, options = {}) {
    const pilot = options.method && options.method !== 'GET' ? window.jospatAnalytics?.context() : '';
    const headers = pilot ? {...options.headers,'X-Jospat-Pilot':pilot} : options.headers;
    const response = await fetch('/api' + path, {credentials:'same-origin', ...options, headers});
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      throw Object.assign(new Error(body.error || 'request_failed'), {status:response.status, code:body.error, section:body.section});
    }
    return response;
  }

  function json(method, data, headers = {}) {
    return {method, headers:{'Content-Type':'application/json', ...headers}, body:JSON.stringify(data)};
  }

  async function load(recover = false) {
    const response = await request('/workspace');
    const data = normalize(await response.json());
    window.jospatAnalytics?.workspaceLoaded(data,account?.id);
    tag = response.headers.get('ETag');
    state = data;
    queued = null;
    problem = null;
    if (recover) {
      try {
        const draft = JSON.parse(sessionStorage.getItem(draftKey));
        if (draft?.data) {
          state = normalize(draft.data);
          queued = draft.data;
          if (draft.tag !== tag) problem = {status:412};
        }
      } catch { /* A browser may disable session storage. */ }
    }
    phase = 'ready';
    activeNoteId = null;
    noteQuery = '';
    activeMapId = null;
    selectedMindNodeId = null;
    mindEditing = null;
    mindHistory.clear();
    mindCollapsed.clear();
    closeGoalEditors();
    focusMessage = '';
    syncFocusAmbienceSettings();
    render();
    paintStatus();
    if (googleMessage) {
      $('status').textContent = googleMessage;
      googleMessage = '';
    }
    if (queued && !problem) schedule();
  }

  async function connect() {
    phase = 'loading';
    render();
    const providers = request('/auth/providers').then(response => response.json()).catch(() => ({}));
    try {
      account = await (await request('/auth/me')).json();
      googleAvailable = (await providers).google === true;
      draftKey = 'jospat.workspace.draft.' + account.id;
      await load(true);
    } catch (error) {
      account = null;
      window.jospatAnalytics?.signedOut();
      googleAvailable = (await providers).google === true;
      phase = error.status === 401 ? 'auth' : 'error';
      render();
    }
  }

  function optionsForAuth() {
    const options = {
      login:['Войти','/auth/login'],
      register:['Зарегистрироваться','/auth/register'],
      verify:['Подтвердить почту','/auth/verify-email'],
      resend:['Отправить код подтверждения','/auth/resend-verification'],
      forgot:['Отправить код восстановления','/auth/forgot-password'],
      reset:['Сменить пароль','/auth/reset-password']
    };
    return options[authMode];
  }

  function panel() {
    if (phase === 'error') return '<section class="panel calendar-api-panel"><p role="alert">Не удалось открыть рабочее пространство.</p><button type="button" data-workspace-retry>Повторить</button></section>';
    if (phase !== 'auth') return '<p class="panel calendar-api-panel" role="status">Загрузка рабочего пространства…</p>';
    const [label] = optionsForAuth();
    const code = authMode === 'verify' || authMode === 'reset';
    const password = code || authMode === 'login' || authMode === 'register';
    const showGoogle = googleAvailable && (authMode === 'login' || authMode === 'register');
    const googleFirst = fromLanding && authMode === 'register';
    const googleButton = showGoogle ? `<button type="button" ${googleFirst ? 'class="primary" ' : ''}data-workspace-google>${googleFirst ? 'Зарегистрироваться через Google' : 'Войти через Google'}</button>` : '';
    const links = [
      ['login','Войти'], ['register','Создать аккаунт'], ['verify','Ввести код подтверждения'],
      ['resend','Запросить код подтверждения'], ['forgot','Забыли пароль?'], ['reset','Ввести код восстановления']
    ];
    return `<section class="panel calendar-api-panel" aria-labelledby="workspace-auth-title">
        <h2 id="workspace-auth-title">${label}</h2>
        ${googleFirst ? googleButton : ''}
        <form data-workspace-auth>
          ${code ? '<label>Код из письма<input name="token" autocomplete="one-time-code" required></label>' :
          `<label>Электронная почта<input name="email" type="email" autocomplete="username" value="${safe(suggestedEmail)}" required></label>`}
          ${password ? `<label>${code ? 'Новый пароль' : 'Пароль'}<input name="password" type="password" autocomplete="${authMode === 'login' ? 'current-password' : 'new-password'}" ${authMode === 'login' ? '' : 'minlength="12"'} required></label>` : ''}
          <button class="primary" type="submit">${label}</button>
          <p role="status">${safe(googleMessage)}</p>
        </form>
        ${googleFirst ? '' : googleButton}
        <div>${links.filter(([mode]) => mode !== authMode).map(([mode,text]) =>
          `<button type="button" data-workspace-auth-mode="${mode}">${text}</button>`).join(' ')}</div>
      </section>`;
  }

  function changeMode(mode, message = '') {
    authMode = mode;
    googleMessage = '';
    render();
    const status = $('view').querySelector('[data-workspace-auth] [role="status"]');
    if (status) status.textContent = message;
  }

  async function submitAuth(form) {
    const submit = form.querySelector('[type="submit"]');
    if (submit.disabled) return;
    const message = form.querySelector('[role="status"]');
    const fields = Object.fromEntries(new FormData(form));
    if (fields.email) suggestedEmail = fields.email.trim();
    const mode = authMode;
    submit.disabled = true;
    try {
      await request(optionsForAuth()[1], json('POST', fields));
      if (mode === 'login') await connect();
      else if (mode === 'register' || mode === 'resend') changeMode('verify','Введи код подтверждения, который придёт на почту.');
      else if (mode === 'forgot') changeMode('reset','Введи код восстановления из письма.');
      else changeMode('login',mode === 'verify' ? 'Почта подтверждена. Войди с выбранным паролем.' : 'Пароль изменён. Войди с новым паролем.');
    } catch (error) {
      const messages = {
        email_not_verified:'Сначала подтверди почту. Можно ввести старый код или запросить новый.',
        invalid_credentials:'Проверь почту и пароль.',
        invalid_or_expired_token:'Код недействителен или истёк. Запроси новый.',
        invalid_password:'Укажи пароль длиной от 12 символов.',
        invalid_email:'Введи корректный email.'
      };
      message.textContent = messages[error.code] || (error.status === 429 ?
        'Слишком много попыток. Попробуй чуть позже.' : error.status === 409 ?
        'Этот адрес уже зарегистрирован.' : 'Не удалось выполнить запрос. Попробуй ещё раз.');
    } finally {
      submit.disabled = false;
    }
  }

  function remember() {
    try {
      if (queued) sessionStorage.setItem(draftKey, JSON.stringify({tag,data:queued}));
      else sessionStorage.removeItem(draftKey);
    } catch { /* Pending edits are still retained in this page. */ }
  }

  function paintStatus() {
    const status = $('workspace-sync');
    if (!status) return;
    status.hidden = !problem && !queued;
    status.replaceChildren();
    if (!problem) {
      status.textContent = queued ? 'Сохраняю изменения…' : '';
      return;
    }
    status.textContent = problem.status === 412 ? 'Данные изменились на сервере. Скачай свою копию в меню «Копия», прежде чем загрузить данные с сервера. ' :
      problem.status === 401 ? 'Сессия истекла. Войди снова, чтобы сохранить правки. ' :
      problem.status === 422 || problem.status === 413 ?
        'Сервер отклонил сохранение' + (problem.section ? ' (' + problem.section + ')' : '') + '. Правки остались открытыми. ' :
        'Изменения ещё не сохранились. ';
    const button = document.createElement('button');
    button.type = 'button';
    button.dataset.workspaceSync = '';
    button.textContent = problem.status === 412 ? 'Загрузить с сервера' : problem.status === 401 ? 'Войти снова' : 'Повторить';
    status.append(button);
  }

  function schedule() {
    clearTimeout(timer);
    timer = setTimeout(() => { void flush(); }, 200);
  }

  function save(data) {
    if (phase !== 'ready' || importing) return false;
    queued = structuredClone(data);
    remember();
    if (problem?.status === 422 || problem?.status === 413) problem = null;
    if (!problem) schedule();
    paintStatus();
    return true;
  }

  function flush() {
    clearTimeout(timer);
    if (saving) return saving;
    if (!queued || problem) return Promise.resolve(!problem);
    saving = (async () => {
      try {
        while (queued) {
          const draft = queued;
          const marked = draft.tasks.filter(task => manualTasks.has(task.id)).map(task => task.id).slice(0,64);
          const headers = {'If-Match':tag};
          if (marked.length && window.jospatAnalytics?.context()) headers['X-Jospat-Pilot-Manual'] = marked.join(',');
          const response = await request('/workspace', json('PUT',draft,headers));
          for (const id of marked) manualTasks.delete(id);
          tag = response.headers.get('ETag');
          if (queued === draft) queued = null;
          remember();
          window.jospatAnalytics?.workspaceSaved(draft);
        }
        return true;
      } catch (error) {
        problem = error;
        window.jospatAnalytics?.saveError();
        remember();
        return false;
      } finally {
        saving = null;
        paintStatus();
      }
    })();
    return saving;
  }

  async function importCopy(data) {
    if (importing) throw new Error('workspace_import_running');
    importing = true;
    try {
      if (!(await flush())) throw new Error('workspace_unsaved');
      const response = await request('/import/jospat',json('POST',{format:backupFormat,version:backupVersion,data}));
      const result = await response.json();
      await load();
      return result;
    } finally {
      importing = false;
    }
  }

  function start() {
    if (!enabled) return;
    const url = new URL(location.href);
    const result = url.searchParams.get('google');
    if (result !== null) {
      if (Object.hasOwn(googleMessages,result)) googleMessage = googleMessages[result];
      url.searchParams.delete('google');
      history.replaceState(history.state,'',url);
    }
    document.addEventListener('submit', event => {
      if (!event.target.matches('[data-workspace-auth]')) return;
      event.preventDefault();
      void submitAuth(event.target);
    });
    document.addEventListener('click', async event => {
      const button = event.target.closest('button');
      if (!button) return;
      if (button.hasAttribute('data-workspace-google')) {
        const context = window.jospatAnalytics?.context();
        location.assign('/api/auth/google/start' + (context ? '?' + new URLSearchParams({pilot:context}) : ''));
      } else if (button.id === 'workspace-google-link') {
        if (await flush()) location.assign('/api/auth/google/link');
        else $('backup-status').textContent = 'Сначала сохрани изменения или скачай копию.';
      } else if (button.dataset.workspaceAuthMode) {
        const email = $('view').querySelector('[name="email"]');
        if (email?.value) suggestedEmail = email.value.trim();
        changeMode(button.dataset.workspaceAuthMode);
      } else if (button.hasAttribute('data-workspace-retry')) {
        await connect();
      } else if (button.hasAttribute('data-workspace-sync')) {
        if (problem?.status === 412) {
          if (confirm('Загрузить данные с сервера и закрыть локальные несохранённые правки?')) {
            const oldKey = draftKey;
            try { await load(); sessionStorage.removeItem(oldKey); }
            catch (error) { problem = error; paintStatus(); }
          }
        } else if (problem?.status === 401) {
          pauseFocusAmbience();
          phase = 'auth';
          render();
        } else {
          problem = null;
          await flush();
        }
      } else if (button.id === 'workspace-logout') {
        if (!(await flush())) {
          $('backup-status').textContent = 'Сначала сохрани изменения или скачай копию.';
          return;
        }
        try {
          await request('/auth/logout',{method:'POST'});
          pauseFocusAmbience();
          $('backup').close();
          account = null;
        window.jospatAnalytics?.signedOut();
          state = normalize({});
          phase = 'auth';
          authMode = 'login';
          render();
          paintStatus();
        } catch {
          $('backup-status').textContent = 'Не удалось выйти. Попробуй ещё раз.';
        }
      }
    });
    window.addEventListener('beforeunload', event => {
      if (!queued) return;
      event.preventDefault();
      event.returnValue = '';
    });
    document.addEventListener('visibilitychange', () => {
      if (document.hidden && queued && !problem) void flush();
    });
    void connect();
  }

  return {enabled,markManualTask:id => { if (window.jospatAnalytics) manualTasks.add(id); }, ready:() => phase === 'ready', email:() => account?.email, google:() => googleAvailable, start, panel, save, flush, importCopy, request};
})();
