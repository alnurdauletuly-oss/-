const supportEndpoint = workspaceAPI.enabled ? '/api/support/reports' : 'https://jospat-support-api.workspace-958129.chatgpt.site/reports';
const supportSections = {
  home:'Сегодня', tasks:'Задачи', calendar:'Календарь', habits:'Привычки', goals:'Цели',
  focus:'Фокус', notes:'Заметки', journal:'Дневник', mind:'Карта мыслей', analytics:'Аналитика'
};
const supportTypes = {bug:'Ошибка', question:'Вопрос', idea:'Предложение'};
let supportRetry;
let sendingSupport = false;

function supportReportLink(section) {
  return '#support?type=bug' + (Object.hasOwn(supportSections,section) ? '&from=' + section : '');
}
function supportScreen(params) {
  const type = Object.hasOwn(supportTypes,params.get('type')) ? params.get('type') : 'question';
  const section = Object.hasOwn(supportSections,params.get('from')) ? params.get('from') : '';
  return `<div class="support-grid">
    <section class="panel support-panel" aria-labelledby="support-form-title">
      <h2 id="support-form-title">Написать в поддержку</h2>
      <form id="support-form">
        <label>Тип обращения<select name="kind">${Object.entries(supportTypes).map(([code,label])=>`<option value="${code}" ${code === type ? 'selected' : ''}>${label}</option>`).join('')}</select></label>
        <label><span>Раздел <small>· необязательно</small></span><select name="section"><option value="">Не выбран</option>
          ${Object.entries(supportSections).map(([code,label])=>`<option value="${code}" ${code === section ? 'selected' : ''}>${label}</option>`).join('')}
        </select></label>
        <label class="support-wide">Тема<input name="subject" required minlength="4" maxlength="100" placeholder="Например, не сохранилась привычка"></label>
        <label class="support-wide">Сообщение<textarea name="message" rows="5" required minlength="10" maxlength="2000" placeholder="Опиши, что произошло и как это повторить"></textarea></label>
        <label class="support-wide"><span>Твоя почта для ответа <small>· необязательно</small></span><input name="reply" type="email" maxlength="160" autocomplete="email"></label>
        <div class="support-wide support-actions"><button class="primary" type="submit" ${sendingSupport ? 'disabled' : ''}>Отправить обращение</button>
          <p id="support-status" class="support-status" role="status"></p></div>
      </form>
    </section>
    <div class="support-side">
      <section class="panel support-panel" aria-labelledby="support-contacts-title">
        <h2 id="support-contacts-title">Контакты</h2>
        <dl class="support-contacts">
          <div><dt>Почта</dt><dd><a href="mailto:alnurdauletuly@gmail.com">alnurdauletuly@gmail.com</a></dd></div>
          <div><dt>Telegram</dt><dd><a href="https://t.me/alii_nu_r" target="_blank" rel="noopener noreferrer">@alii_nu_r</a></dd></div>
        </dl>
      </section>
      <section class="panel support-panel support-help" aria-labelledby="support-help-title">
        <h2 id="support-help-title">Частые вопросы</h2>
        <details><summary>Как сообщить об ошибке?</summary><p>Выбери «Ошибка» и укажи раздел. Напиши, что ты сделал перед сбоем и какой результат ожидал.</p></details>
        <details><summary>Где скачать копию данных?</summary><p>Нажми «Копия» в верхней панели JOSPAT, затем «Скачать копию».</p></details>
      </section>
    </div>
  </div>`;
}

async function submitSupport(event) {
  const form = event.target;
  if (form.id !== 'support-form') return;
  event.preventDefault();
  if (sendingSupport) return;

  const fields = Object.fromEntries(new FormData(form));
  for (const name of ['subject','message','reply']) fields[name] = fields[name].trim();
  const status = $('support-status');
  if (fields.subject.length < 4 || fields.message.length < 10) {
    status.textContent = 'Добавь тему и коротко опиши обращение.';
    return;
  }
  const signature = JSON.stringify(fields);
  if (supportRetry?.signature !== signature) supportRetry = {signature,id:crypto.randomUUID()};
  const button = form.querySelector('button[type="submit"]');
  sendingSupport = button.disabled = true;
  status.textContent = 'Отправляем обращение…';
  let message;
  try {
    const response = await fetch(supportEndpoint,{
      method:'POST',
      headers:{'Content-Type':'application/json'},
      body:JSON.stringify({...fields,id:supportRetry.id}),
      signal:AbortSignal.timeout(12000)
    });
    if (response.status === 429) message = 'Слишком много обращений. Попробуй чуть позже.';
    else if (response.status === 400) message = 'Проверь тему, сообщение и почту для ответа.';
    else {
      if (!response.ok || (await response.json()).id !== supportRetry.id) throw new Error('Support unavailable');
      message = 'Обращение отправлено.';
      supportRetry = null;
      if (['kind','section','subject','message','reply'].every(name => form.elements[name].value.trim() === fields[name])) form.reset();
    }
  } catch {
    message = 'Не удалось отправить. Попробуй снова или напиши в Telegram.';
  } finally {
    sendingSupport = false;
    const currentForm = $('support-form');
    if (currentForm) {
      currentForm.querySelector('button[type="submit"]').disabled = false;
      $('support-status').textContent = message;
    } else feedback(message);
  }
}
