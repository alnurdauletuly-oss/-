const kinds = {bug:'Ошибка',question:'Вопрос',idea:'Предложение'};
const statuses = {new:'Новый',work:'В работе',closed:'Закрыто'};
const style = {new:'new',work:'work',closed:'ok'};
const sections = {
  home:'Сегодня', tasks:'Задачи', calendar:'Календарь', habits:'Привычки', goals:'Цели',
  focus:'Фокус', notes:'Заметки', journal:'Дневник', mind:'Карта мыслей', analytics:'Аналитика'
};
const date = new Intl.DateTimeFormat('ru-RU',{day:'numeric',month:'short',hour:'2-digit',minute:'2-digit',timeZone:'Asia/Almaty'});

async function call(path,options = {}) {
  const response = await fetch('/api/support' + path,{...options,signal:AbortSignal.timeout(10000)});
  if (!response.ok || !response.headers.get('content-type')?.startsWith('application/json')) throw new Error('Support unavailable');
  return response.json();
}

export function supportInbox(view,{present,dialog,safe,notify,kind,fixedKind,title = 'Входящие из приложения'}) {
  const types = fixedKind ? [[kind,kinds[kind]]] : Object.entries(kinds);
  view.innerHTML = `<section class="panel" aria-labelledby="inbox-title">
    <div class="section-head"><h2 id="inbox-title">${safe(title)}</h2><button type="button" data-inbox-refresh>Обновить</button></div>
    <div class="inline-filters">
      <label>Тип обращения<select name="kind" ${fixedKind ? 'disabled' : ''}>${fixedKind ? '' : '<option value="">Все типы</option>'}
        ${types.map(([key,label])=>`<option value="${key}" ${kind === key ? 'selected' : ''}>${label}</option>`).join('')}</select></label>
      <label>Статус<select name="status"><option value="">Все статусы</option>
        ${Object.entries(statuses).map(([key,label])=>`<option value="${key}">${label}</option>`).join('')}</select></label>
    </div>
    <p class="hint inbox-status" role="status"></p>
    <div class="inbox-list"></div>
    <button class="inbox-more" type="button" hidden>Загрузить ещё</button>
  </section>`;
  const panel = view.firstElementChild;
  const list = panel.querySelector('.inbox-list');
  const status = panel.querySelector('.inbox-status');
  const more = panel.querySelector('.inbox-more');
  let sequence = 0;
  let items = [], cursor = '';

  function showRows() {
    list.innerHTML = items.length ? `<div class="table-wrap" tabindex="0" role="region" aria-label="Таблица обращений">
      <table><thead><tr><th>Обращение</th><th>Тип</th><th>Раздел</th><th>Дата</th><th>Статус</th></tr></thead>
      <tbody>${items.map(item=>`<tr>
        <td><button type="button" class="table-link" data-inbox-open="${safe(item.id)}">${safe(item.subject)}</button></td>
        <td data-label="Тип">${safe(kinds[item.kind] || '—')}</td>
        <td data-label="Раздел">${safe(sections[item.section] || '—')}</td>
        <td data-label="Дата">${safe(date.format(item.created_at))}</td>
        <td data-label="Статус"><span class="tag ${style[item.status] || ''}">${safe(statuses[item.status] || '—')}</span></td>
      </tr>`).join('')}</tbody></table></div>` : '<p class="empty">Обращений по этим условиям пока нет.</p>';
    more.hidden = !cursor;
    more.disabled = false;
  }

  async function load(append = false) {
    const current = ++sequence;
    const params = new URLSearchParams();
    for (const name of ['kind','status']) {
      const value = panel.querySelector(`[name="${name}"]`).value;
      if (value) params.set(name,value);
    }
    if (append && cursor) params.set('before',cursor);
    if (!append) { items = []; cursor = ''; list.replaceChildren();more.hidden = true; }
    status.textContent = 'Загружаем обращения…';
    more.disabled = true;
    try {
      const data = await call('?' + params);
      if (sequence !== current || !panel.isConnected) return;
      items = append ? [...items,...data.items] : data.items;
      cursor = data.next;
      status.textContent = '';
      showRows();
    } catch {
      if (sequence !== current || !panel.isConnected) return;
      status.textContent = 'Не удалось загрузить обращения. Попробуй обновить список.';
      more.disabled = false;
    }
  }

  function showRequest(item) {
    present(item.subject,`<p class="detail-meta"><span>${safe(kinds[item.kind])}</span><span>${safe(sections[item.section] || 'Раздел не указан')}</span>
      <span>${safe(date.format(item.created_at))}</span></p>
      <p class="inbox-message">${safe(item.message)}</p>
      ${item.reply_email ? `<p class="detail-meta"><span>Почта для ответа</span><a class="text-link" href="mailto:${safe(encodeURIComponent(item.reply_email).replace('%40','@'))}">${safe(item.reply_email)}</a></p>` : ''}
      <form class="dialog-form inbox-form"><label>Статус<select name="status">
        ${Object.entries(statuses).map(([key,label])=>`<option value="${key}" ${item.status === key ? 'selected' : ''}>${label}</option>`).join('')}
      </select></label><button type="submit" class="primary">Сохранить статус</button><p class="hint" role="status"></p></form>`);
    const form = dialog.querySelector('.inbox-form');
    form.addEventListener('submit',async event => {
      event.preventDefault();
      const button = form.querySelector('button');
      if (button.disabled) return;
      button.disabled = true;
      try {
        await call('/' + encodeURIComponent(item.id),{
          method:'PATCH',headers:{'Content-Type':'application/json'},body:JSON.stringify({status:form.elements.status.value})
        });
        if (form.isConnected && dialog.open) dialog.close();
        notify('Статус сохранён.');
        if (panel.isConnected) await load();
      } catch {
        if (form.isConnected) form.querySelector('[role="status"]').textContent = 'Не удалось сохранить статус. Попробуй ещё раз.';
      } finally { button.disabled = false; }
    });
  }

  panel.querySelector('[data-inbox-refresh]').addEventListener('click',() => load());
  for (const field of panel.querySelectorAll('select')) field.addEventListener('change',() => load());
  more.addEventListener('click',() => load(true));
  list.addEventListener('click',event => {
    const button = event.target.closest('[data-inbox-open]');
    const item = button && items.find(entry=>entry.id === button.dataset.inboxOpen);
    if (item) showRequest(item);
  });
  void load();
}
