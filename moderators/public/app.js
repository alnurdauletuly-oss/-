import {loadAnalytics,epoch,dayMs,sources,devices,issues,statuses,statusClass} from './analytics-data.js';
import {supportInbox} from './inbox.js?v=2';

const $ = id => document.getElementById(id);
const filters = $('global-filters');
const view = $('view');
const dialog = $('details');
const report = await loadAnalytics().catch(() => null);
const {earliestDay = 0, latestDay = 0, people = [], sessions = []} = report || {};
const feedback = [];
const defaults = {period:14, source:'all', device:'all'};
const formats = {
  integer:new Intl.NumberFormat('ru-RU'),
  day:new Intl.DateTimeFormat('ru-RU',{day:'numeric',month:'short',timeZone:'Asia/Almaty'}),
  date:new Intl.DateTimeFormat('ru-RU',{day:'numeric',month:'short',year:'numeric',timeZone:'Asia/Almaty'}),
  time:new Intl.DateTimeFormat('ru-RU',{hour:'2-digit',minute:'2-digit',second:'2-digit',timeZone:'Asia/Almaty'})
};
const routes = {
  overview:{title:'Обзор', intro:'Первое действие, возвраты и сбои в бета-версии JOSPAT.'},
  sessions:{title:'Сессии', intro:'Первый визит участника и его активность в JOSPAT.'},
  errors:{title:'Ошибки', intro:'Повторяющиеся сбои, затронутые пользователи и связанные сессии.'},
  feedback:{title:'Отзывы', intro:'Разбирай сообщения участников и отмечай, что уже исправлено.'},
  support:{title:'Обращения', intro:'Ошибки, вопросы и предложения, отправленные из формы поддержки JOSPAT.'}
};
const stages = [
  {id:'landing', label:'Открыли лендинг', color:'#a4c8fc', test:person => person.landing},
  {id:'opened', label:'Открыли JOSPAT', color:'#89cebe', test:person => person.landing && person.opened},
  {id:'activated', label:'Первое полезное действие', color:'#c4f55a', test:person => person.landing && person.activated}
];
const outcomes = {ok:{title:'Полезное действие', style:'ok'}, error:{title:'Ошибка', style:'alert'}, idle:{title:'Без результата',style:''}};
const sessionIndex = new Map(sessions.map(session => [session.id,session]));
const peopleIndex = new Map(people.map(person => [person.id,person]));
const feedbackIndex = new Map(feedback.map(item => [item.id,item]));
const firstVisits = new Map();
const firstActions = new Map();
for (const session of sessions) {
  if (session.first) firstVisits.set(session.person.id,session);
  const event = session.events.find(entry => entry.primary);
  if (event && !firstActions.has(session.person.id)) firstActions.set(session.person.id,{session,event});
}
sessions.sort((a,b) => b.day - a.day || b.start - a.start);

const stateKey = 'jospat.moderators.live.v1';
let local = {notes:{},status:{}};
try {
  const saved = JSON.parse(localStorage.getItem(stateKey));
  if (saved && saved.notes && saved.status) local = saved;
} catch { /* Notes remain available for this page. */ }

let route = '';
let sessionView = 'participants';
const sessionDefaults = {query:'',outcome:'all',stage:'',issue:'',person:'',days:0,page:1};
let sessionFilter = {...sessionDefaults};
const allDays = latestDay - earliestDay + 1;
const activityPeriods = {
  day:{label:'За день',days:1},
  month:{label:'За месяц',days:30},
  all:{label:'За всё время',days:allDays}
};
const participantFilter = {query:'',page:1};
const activityFilter = {query:'',page:1,period:'all'};
let feedbackFilter = 'all';
let chartObserver;
let noticeTimer;
const pageSize = 12;

function safe(value) {
  return String(value).replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
}
function number(value) { return formats.integer.format(value); }
function participantLabel(id) { return 'U-' + id.slice(0,8); }
function sessionLabel(id) { return 'S-' + id.split('.')[1].slice(0,8); }
function when(day,seconds = 0) { return new Date(epoch + day * dayMs + seconds * 1000); }
function dayText(day) { return formats.day.format(when(day)); }
function visitDate(visit) { return `${dayText(visit.day)} · ${formats.time.format(when(visit.day,visit.start)).slice(0,5)}`; }
function dateRange(from,to) { return formats.date.formatRange(when(from),when(to)); }
function activeTime(total) {
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor(total / 60) % 60;
  const seconds = total % 60;
  return [hours ? hours + ' ч' : '', minutes ? minutes + ' мин' : '', seconds ? seconds + ' с' : ''].filter(Boolean).join(' ') || '0 с';
}
function percent(part,total) { return total ? Math.round(part / total * 100) : null; }
function rateText(part,total) { return total ? percent(part,total) + '%' : '—'; }
function tag(label,style = '') { return `<span class="tag ${style}">${safe(label)}</span>`; }
function getStatus(item) {
  const stored = local.status[item.id];
  return Object.hasOwn(statuses,stored) ? stored : item.status;
}
function notify(message) {
  clearTimeout(noticeTimer);
  $('announcement').textContent = message;
  noticeTimer = setTimeout(() => { $('announcement').textContent = ''; },3100);
}
function persist() {
  try { localStorage.setItem(stateKey,JSON.stringify(local)); return true; }
  catch { return false; }
}
function selection() {
  return {period:Number(filters.elements.period.value),source:filters.elements.source.value,device:filters.elements.device.value};
}
function dataset(days) {
  const active = selection();
  const from = latestDay - (days || active.period) + 1;
  const inGroup = person => (active.source === 'all' || person.source === active.source) &&
    (active.device === 'all' || person.device === active.device);
  return {from, inGroup, cohort:people.filter(person => person.day >= from && inGroup(person)), records:sessions.filter(session => session.day >= from && inGroup(session.person))};
}
function outcome(session) {
  if (session.events.some(event => event.error)) return 'error';
  return session.events.some(event => event.primary) ? 'ok' : 'idle';
}
function visitGroups(records) {
  const groups = new Map();
  for (const session of records) {
    if (!session.activeSeconds) continue;
    const id = session.person.id;
    if (!groups.has(id)) groups.set(id,[]);
    groups.get(id).push(session);
  }
  return groups;
}
function visitTime(visits) { return visits.reduce((sum,visit) => sum + visit.activeSeconds,0); }
function sectionTimes(visits) {
  const time = new Map();
  for (const visit of visits) {
    for (const [section,seconds] of Object.entries(visit.activeSections)) {
      time.set(section,(time.get(section) || 0) + seconds);
    }
  }
  return [...time].sort(([a,aTime],[b,bTime]) => bTime - aTime || a.localeCompare(b,'ru'));
}
function activityDays() { return activityPeriods[activityFilter.period].days; }
function activityPeriodControl(id = '') {
  return `<div class="member-period" role="group" aria-label="Период активности">
    ${Object.entries(activityPeriods).map(([key,item]) => `<button type="button" data-activity-period="${key}" ${id ? `data-activity-profile="${id}"` : ''}
      aria-pressed="${key === activityFilter.period}">${item.label}</button>`).join('')}
  </div>`;
}
function visitTimestamp(visit) {
  return `<time datetime="${when(visit.day,visit.start).toISOString()}">${visitDate(visit)}</time>`;
}
function groupErrors(records) {
  return Object.entries(issues).map(([code,issue]) => {
    const related = records.filter(session => session.events.some(event => event.error === code));
    const count = related.reduce((sum,session) => sum + session.events.filter(event => event.error === code).length,0);
    return {code,issue,related,count,unique:new Set(related.map(session => session.person.id)).size};
  }).filter(group => group.count).sort((a,b) => b.count - a.count);
}
function matchingFeedback(data) {
  const records = new Set(data.records.map(session => session.id));
  const active = selection();
  const all = active.source === 'all' && active.device === 'all';
  return feedback.filter(item => item.day >= data.from && (all || records.has(item.session)));
}
function refreshBadges(data = dataset()) {
  const badges = {'error-count':groupErrors(data.records).length, 'feedback-count':matchingFeedback(data).filter(item => getStatus(item) === 'new').length};
  for (const [id,count] of Object.entries(badges)) {
    $(id).textContent = count;
    $(id).hidden = !count;
  }
}
function retention(cohort,offset) {
  const eligible = cohort.filter(person => person.opened && person.day + offset < latestDay);
  return {total:eligible.length, kept:eligible.filter(person => person['d' + offset]).length};
}
function metric(label,value,subline,featured = false) {
  return `<article class="metric${featured ? ' featured' : ''}"><h2>${label}</h2><strong>${value}</strong><small>${subline}</small></article>`;
}

function overview(data) {
  const {from,records} = data;
  const cohort = data.cohort.filter(person => person.landing);
  const steps = stages.map(stage => cohort.filter(stage.test).length);
  const next = retention(cohort,1);
  const week = retention(cohort,7);
  const errors = groupErrors(records);
  const daily = Array.from({length:latestDay - from + 1},(_,i) => {
    const day = from + i;
    const visits = cohort.filter(person => person.day === day);
    return {day,visits:visits.length,opened:visits.filter(person => person.opened).length};
  });
  view.innerHTML = `<section class="metrics" aria-label="Ключевые показатели">
    ${metric('Посетители лендинга',number(steps[0]),'Уникальные посетители')}
    ${metric('Открыли JOSPAT',number(steps[1]),rateText(steps[1],steps[0]) + ' от посетителей')}
    ${metric('Первое полезное действие',number(steps[2]),rateText(steps[2],steps[1]) + ' от открывших JOSPAT',true)}
    ${metric('Вернулись на следующий день',rateText(next.kept,next.total),number(next.kept) + ' из ' + number(next.total) + ' пользователей')}
  </section>
  <div class="overview-grid">
    <section class="panel" aria-labelledby="trend-title">
      <div class="section-head"><h2 id="trend-title">Посещения по дням</h2><div class="legend"><span><i></i>Лендинг</span><span><i style="--marker:var(--blue)"></i>Приложение</span></div></div>
      <canvas id="trend" class="trend" role="img" aria-label="График посещений лендинга и первого входа в приложение по дням"></canvas>
      <details class="chart-values"><summary>Значения по дням</summary><table><thead><tr><th>Дата</th><th>Лендинг</th><th>Приложение</th></tr></thead><tbody>
      ${daily.map(row => `<tr><td>${dayText(row.day)}</td><td>${number(row.visits)}</td><td>${number(row.opened)}</td></tr>`).join('')}
      </tbody></table></details>
    </section>
    <section class="panel" aria-labelledby="funnel-title">
      <div class="section-head"><h2 id="funnel-title">Воронка первого входа</h2><span>От посетителей</span></div>
      <ol class="funnel">${stages.map((stage,i) => `<li><button type="button" class="funnel-step" data-stage="${stage.id}">
        <span class="funnel-name">${stage.label}</span><span class="funnel-amount">${number(steps[i])}<small>${rateText(steps[i],steps[0])}</small></span>
        <span class="track" aria-hidden="true"><span style="--pct:${percent(steps[i],steps[0]) || 0}%;--fill:${stage.color}"></span></span>
      </button></li>`).join('')}</ol>
      <div class="retention"><span>Вернулись через неделю</span><strong>${rateText(week.kept,week.total)}</strong>
        <small>${week.total ? `${number(week.kept)} из ${number(week.total)} с полными 7 днями наблюдения` : 'Для этой выборки ещё нет полных 7 дней'}</small></div>
    </section>
    <section class="panel" aria-labelledby="sources-title">
      <div class="section-head"><h2 id="sources-title">Источники приглашений</h2><span>Посетители лендинга</span></div>
      <ul class="source-list">${Object.entries(sources).map(([id,item]) => {
        const total = cohort.filter(person => person.source === id).length;
        return `<li><span><i class="source-dot" aria-hidden="true" style="--marker:${item.color}"></i>${item.label}</span><b>${number(total)} <small class="hint">· ${rateText(total,steps[0])}</small></b></li>`;
      }).join('')}</ul>
    </section>
    <section class="panel" aria-labelledby="issue-overview">
      <div class="section-head"><h2 id="issue-overview">Сбои в периоде</h2><a class="text-link" href="#errors">Все ошибки</a></div>
      ${errors.length ? `<ul class="source-list">${errors.slice(0,4).map(group => `<li><span>${group.issue.title}</span><b>${number(group.count)}</b></li>`).join('')}</ul>` :
        '<p class="empty">Для этих фильтров ошибок нет.</p>'}
    </section>
  </div>`;
  const canvas = $('trend');
  chartObserver = new ResizeObserver(() => drawTrend(canvas,daily));
  chartObserver.observe(canvas);
  drawTrend(canvas,daily);
}

function drawTrend(canvas,rows) {
  const {width,height} = canvas.getBoundingClientRect();
  if (width < 50) return;
  const scale = window.devicePixelRatio || 1;
  canvas.width = Math.round(width * scale);
  canvas.height = Math.round(height * scale);
  const ctx = canvas.getContext('2d');
  ctx.scale(scale,scale);
  const left = 31, right = width - 12, top = 17, bottom = height - 25;
  const maximum = Math.max(10,Math.ceil(Math.max(...rows.map(row => row.visits)) / 10) * 10);
  const x = i => left + i * (right - left) / (rows.length - 1);
  const y = n => bottom - n * (bottom - top) / maximum;
  ctx.font = '12px system-ui, sans-serif';
  ctx.fillStyle = '#a8b5af';
  ctx.strokeStyle = '#303b3c';
  ctx.lineWidth = 1;
  ctx.textAlign = 'right';
  for (let i = 0; i <= 4; i++) {
    const value = Math.round(i * maximum / 4);
    const v = Math.round(y(value)) + .5;
    ctx.beginPath();ctx.moveTo(left,v);ctx.lineTo(right,v);ctx.stroke();
    ctx.fillText(value,left - 7,v + 4);
  }
  const stride = Math.ceil((rows.length - 1) / (width < 440 ? 3 : 6));
  rows.forEach((row,i) => {
    if (i !== rows.length - 1 && (i % stride || rows.length - 1 - i < stride / 2)) return;
    ctx.textAlign = i === 0 ? 'left' : i === rows.length - 1 ? 'right' : 'center';
    ctx.fillText(dayText(row.day).replace(' нояб.',''),x(i),height - 5);
  });
  function line(key) {
    ctx.beginPath();
    rows.forEach((row,i) => {
      const position = [x(i),y(row[key])];
      if (i === 0) ctx.moveTo(...position);
      else ctx.lineTo(...position);
    });
  }
  const area = ctx.createLinearGradient(0,top,0,bottom);
  area.addColorStop(0,'#c4f55a43');
  area.addColorStop(1,'#c4f55a04');
  line('visits');
  ctx.lineTo(x(rows.length - 1),bottom);ctx.lineTo(x(0),bottom);ctx.closePath();
  ctx.fillStyle = area;ctx.fill();
  ctx.lineWidth = 2.2;ctx.lineJoin = 'round';
  for (const [key,color] of [['visits','#c4f55a'],['opened','#94b9fc']]) {
    line(key);ctx.strokeStyle = color;ctx.stroke();
    ctx.beginPath();ctx.arc(x(rows.length - 1),y(rows.at(-1)[key]),3.3,0,Math.PI * 2);
    ctx.fillStyle = color;ctx.fill();
  }
}

function sessionTabs() {
  return `<nav class="session-tabs" aria-label="Участники и сессии">
    <a href="#sessions?view=participants" ${sessionView === 'participants' ? 'aria-current="page"' : ''}>Участники</a>
    <a href="#sessions?view=sessions" ${sessionView !== 'participants' ? 'aria-current="page"' : ''}>Сессии</a>
  </nav>`;
}
function pageItems(items,options) {
  const pages = Math.max(1,Math.ceil(items.length / pageSize));
  options.page = Math.min(pages,Math.max(1,options.page));
  const offset = (options.page - 1) * pageSize;
  const footer = `<div class="pagination"><span>${number(offset + 1)}–${number(Math.min(offset + pageSize,items.length))} из ${number(items.length)}</span><div>
    <button type="button" data-page="-1" ${options.page === 1 ? 'disabled' : ''}>Назад</button><button type="button" data-page="1" ${options.page === pages ? 'disabled' : ''}>Далее</button>
  </div></div>`;
  return {rows:items.slice(offset,offset + pageSize),footer};
}
function sessionsPage(data) {
  if (sessionView === 'participants') { participantsPage(data);return; }
  if (sessionView === 'sessions') { activityPage(data);return; }
  const participant = peopleIndex.get(sessionFilter.person);
  const condition = participant ? `${participant.nickname} · ${participant.id}` :
    issues[sessionFilter.issue]?.title || stages.find(stage => stage.id === sessionFilter.stage)?.label;
  view.innerHTML = sessionTabs() + `<section class="panel" aria-labelledby="sessions-title">
    <div class="section-head"><h2 id="sessions-title">Лента сессий</h2><span id="session-total"></span></div>
    <div class="inline-filters">
      <label>Поиск по ID<input id="session-query" type="search" placeholder="Например, S-1201" value="${safe(sessionFilter.query)}"></label>
      <label>Результат<select id="session-outcome"><option value="all">Любой результат</option>${Object.entries(outcomes).map(([id,item]) => `<option value="${id}" ${id === sessionFilter.outcome ? 'selected' : ''}>${item.title}</option>`).join('')}</select></label>
      <a class="text-link" href="#sessions?view=sessions">К сводке сессий</a>
      ${condition ? `<button type="button" id="clear-session-segment">Убрать условие</button>` : ''}
    </div>
    ${condition ? `<p class="hint">${safe(condition)}</p>` : ''}
    <div id="session-list"></div>
  </section>`;
  sessionRows(data);
}
function sessionRows(data = dataset(sessionFilter.days)) {
  const stage = stages.find(item => item.id === sessionFilter.stage);
  const query = sessionFilter.query.trim().toLowerCase();
  const items = data.records.filter(session => (!query || `${session.id} ${participantLabel(session.person.id)} ${sessionLabel(session.id)}`.toLowerCase().includes(query)) &&
    (sessionFilter.outcome === 'all' || outcome(session) === sessionFilter.outcome) &&
    (!stage || (session.landingFirst && stage.test(session.person))) &&
    (!sessionFilter.issue || session.events.some(event => event.error === sessionFilter.issue)) &&
    (!sessionFilter.person || (session.activeSeconds && sessionFilter.person === session.person.id)));
  const {rows,footer} = pageItems(items,sessionFilter);
  $('session-total').textContent = 'Найдено ' + number(items.length);
  $('session-list').innerHTML = items.length ? `<div class="table-wrap" tabindex="0" role="region" aria-label="Таблица сессий"><table><thead>
    <tr><th>Сессия</th><th>Начало</th><th>Источник</th><th>Устройство</th><th>Результат</th></tr>
    </thead><tbody>${rows.map(session => {
      const result = outcomes[outcome(session)];
      return `<tr><td><button class="table-link mono" data-session="${session.id}">${sessionLabel(session.id)}</button><small class="subline">${participantLabel(session.person.id)}${local.notes[session.id] ? ' · есть заметка' : ''}</small></td>
        <td data-label="Начало">${visitTimestamp(session)}</td>
        <td data-label="Источник">${sources[session.person.source].label}</td><td data-label="Устройство">${devices[session.person.device]}</td><td data-label="Результат">${tag(result.title,result.style)}</td></tr>`;
    }).join('')}</tbody></table></div>${footer}` : '<p class="empty">Сессий по этим условиям нет.</p>';
}

function participantIdentity(person,action) {
  return `<div class="participant-identity">
    <span class="avatar" aria-hidden="true">${safe(person.nickname[0])}</span>
    <div><button type="button" class="table-link" data-${action}="${person.id}">${safe(person.nickname)}</button>
    <small class="subline mono">${participantLabel(person.id)}</small></div></div>`;
}
function matchesParticipant(person,query) {
  return `${person.nickname} ${person.id} ${participantLabel(person.id)}`.toLowerCase().includes(query);
}
function participantsPage(data) {
  view.innerHTML = sessionTabs() + `<section class="panel" aria-labelledby="participants-title">
    <div class="section-head"><h2 id="participants-title">Участники</h2><span id="participant-total"></span></div>
    <div class="inline-filters"><label>Поиск по нику или коду<input id="participant-query" type="search" placeholder="Например, Aru или U-0241" value="${safe(participantFilter.query)}"></label></div>
    <div id="participant-list"></div>
  </section>`;
  participantRows(data);
}
function participantRows(data = dataset(allDays)) {
  const query = participantFilter.query.trim().toLowerCase();
  const items = data.records.filter(visit => visit.first && matchesParticipant(visit.person,query));
  const {rows,footer} = pageItems(items,participantFilter);
  $('participant-total').textContent = 'Найдено ' + number(items.length);
  $('participant-list').innerHTML = items.length ? `<div class="table-wrap" tabindex="0" role="region" aria-label="Таблица участников"><table>
    <thead><tr><th>Участник</th><th>Первый визит</th><th>Откуда пришёл</th><th>Устройство</th></tr></thead>
    <tbody>${rows.map(visit => {
      const {person} = visit;
      return `<tr><td>${participantIdentity(person,'participant')}</td>
        <td data-label="Первый визит">${visitTimestamp(visit)}</td>
        <td data-label="Откуда пришёл">${sources[person.source].label}</td>
        <td data-label="Устройство">${devices[person.device]}</td></tr>`;
    }).join('')}</tbody></table></div>${footer}` : '<p class="empty">Участников по этим условиям нет.</p>';
}
function activityPage(data) {
  view.innerHTML = sessionTabs() + `<section class="panel" aria-labelledby="activity-title">
    <div class="section-head"><h2 id="activity-title">Сессии участников</h2><button type="button" class="table-link" data-visit-feed>Открыть ленту визитов</button></div>
    <div class="inline-filters participant-filters">
      <label>Поиск по нику или коду<input id="activity-query" type="search" placeholder="Например, Aru или U-0241" value="${safe(activityFilter.query)}"></label>
      ${activityPeriodControl()}
    </div>
    <p class="hint" id="activity-total"></p>
    <div id="activity-list"></div>
  </section>`;
  activityRows(data);
}
function activityRows(data = dataset(activityDays())) {
  const query = activityFilter.query.trim().toLowerCase();
  const items = [...visitGroups(data.records).values()].filter(visits => matchesParticipant(visits[0].person,query));
  const {rows,footer} = pageItems(items,activityFilter);
  $('activity-total').textContent = 'Найдено ' + number(items.length);
  $('activity-list').innerHTML = items.length ? `<div class="table-wrap" tabindex="0" role="region" aria-label="Активность участников"><table>
    <thead><tr><th>Участник</th><th>Визиты</th><th>Активное время</th><th>Время по разделам</th><th>Последний визит</th></tr></thead>
    <tbody>${rows.map(visits => {
      const latest = visits[0];
      return `<tr><td>${participantIdentity(latest.person,'activity')}</td>
        <td data-label="Визиты" class="mono">${number(visits.length)}</td><td data-label="Активное время">${activeTime(visitTime(visits))}</td>
        <td data-label="Время по разделам"><ul class="section-times">${sectionTimes(visits).map(([section,seconds]) => `<li><span>${safe(section)}</span><span>${activeTime(seconds)}</span></li>`).join('')}</ul></td>
        <td data-label="Последний визит">${visitTimestamp(latest)}</td></tr>`;
    }).join('')}</tbody></table></div>${footer}` : '<p class="empty">За этот период нет сессий по выбранным условиям.</p>';
}

function errorsPage(data) {
  const groups = groupErrors(data.records);
  const affected = new Set(groups.flatMap(group => group.related.map(session => session.person.id))).size;
  view.innerHTML = `<section class="panel" aria-labelledby="errors-title">
    <div class="section-head"><h2 id="errors-title">Повторяющиеся ошибки</h2><a class="text-link" href="#support?kind=bug">Обращения об ошибках</a></div>
    <div class="issue-summary"><span><strong>${number(groups.reduce((sum,group) => sum + group.count,0))}</strong> случаев</span><span><strong>${number(affected)}</strong> затронутых пользователей</span></div>
    ${groups.length ? `<div class="table-wrap" tabindex="0" role="region" aria-label="Таблица ошибок"><table><thead>
      <tr><th>Ошибка</th><th>Раздел</th><th>Случаев</th><th>Пользователей</th><th>Последний случай</th></tr>
      </thead><tbody>${groups.map(group => `<tr>
        <td><button class="table-link" data-issue="${group.code}">${group.issue.title}</button></td>
        <td data-label="Раздел">${group.issue.section}</td><td data-label="Случаев">${number(group.count)}</td><td data-label="Пользователей">${number(group.unique)}</td><td data-label="Последний случай">${dayText(group.related[0].day)}</td>
      </tr>`).join('')}</tbody></table></div>` : '<p class="empty">В выбранной группе ошибок нет.</p>'}
  </section>`;
}

function feedbackPage(data) {
  view.innerHTML = `<section class="panel" aria-labelledby="feedback-title">
    <div class="section-head"><h2 id="feedback-title">Отзывы участников</h2><a class="text-link" href="#support">Обращения из приложения</a></div>
    <div class="inline-filters"><label>Статус<select id="review-filter"><option value="all">Все статусы</option>
      ${Object.entries(statuses).map(([id,label]) => `<option value="${id}" ${id === feedbackFilter ? 'selected' : ''}>${label}</option>`).join('')}
    </select></label><span id="feedback-total" class="hint"></span></div>
    <div id="feedback-list"></div>
  </section>`;
  feedbackRows(data);
}
function feedbackRows(data = dataset()) {
  const items = matchingFeedback(data).filter(item => feedbackFilter === 'all' || getStatus(item) === feedbackFilter);
  $('feedback-total').textContent = 'Найдено ' + number(items.length);
  $('feedback-list').innerHTML = items.length ? `<div class="table-wrap" tabindex="0" role="region" aria-label="Таблица отзывов"><table><thead>
    <tr><th>Отзыв</th><th>Раздел</th><th>Дата</th><th>Статус</th></tr></thead><tbody>
    ${items.map(item => {
      const status = getStatus(item);
      return `<tr><td><button class="table-link" data-review="${item.id}">${item.title}</button><small class="subline">${item.id}${item.session ? ' · сессия приложена' : ''}</small></td>
        <td data-label="Раздел">${item.section}</td><td data-label="Дата">${dayText(item.day)}</td><td data-label="Статус">${tag(statuses[status],statusClass[status])}</td></tr>`;
    }).join('')}</tbody></table></div>` : '<p class="empty">Отзывов по этим условиям нет.</p>';
}

function present(title,body) {
  dialog.innerHTML = `<header class="dialog-head"><h2 id="detail-title">${safe(title)}</h2><button type="button" class="close" data-close aria-label="Закрыть">×</button></header><div class="dialog-content">${body}</div>`;
  if (!dialog.open) dialog.showModal();
  dialog.querySelector('[data-close]').focus();
}
function timeOffset(seconds) {
  return [Math.floor(seconds / 60),seconds % 60].map(n => String(n).padStart(2,'0')).join(':');
}
function showParticipant(id) {
  const visit = firstVisits.get(id);
  if (!visit) return;
  const {person} = visit;
  const opened = visit.events.find(event => event.section !== 'Лендинг');
  present(person.nickname,`<p class="detail-meta"><span class="mono">${participantLabel(id)}</span></p>
    <dl class="participant-metrics profile-first">
      <div><dt>Первый визит</dt><dd>${visitTimestamp(visit)}</dd></div>
      <div><dt>Откуда пришёл</dt><dd>${sources[person.source].label}</dd></div>
      <div><dt>Устройство при первом визите</dt><dd>${devices[person.device]}</dd></div>
      <div><dt>Открыл приложение</dt><dd>${opened ? visitTimestamp({...visit,start:visit.start + opened.at}) : 'Остался на лендинге'}</dd></div>
    </dl>
    <button class="primary" type="button" data-activity="${id}">Посмотреть сессии</button>`);
}
function showActivity(id) {
  const person = peopleIndex.get(id);
  if (!person) return;
  const data = dataset(activityDays());
  const visits = visitGroups(data.records).get(id) || [];
  const latest = visits[0];
  const sections = sectionTimes(visits);
  const seconds = visitTime(visits);
  const errors = visits.filter(visit => outcome(visit) === 'error').length;
  const first = firstActions.get(id);
  present('Сессии · ' + person.nickname,`<p class="detail-meta"><span class="mono">${participantLabel(id)}</span></p>
    ${activityPeriodControl(id)}
    <section aria-labelledby="participant-period">
      <h3 class="hint" id="participant-period">${dateRange(data.from,latestDay)}</h3>
      <dl class="participant-metrics">
        <div><dt>Визиты в JOSPAT</dt><dd data-profile-visits>${number(visits.length)}</dd></div>
        <div><dt>Активное время</dt><dd data-profile-time>${activeTime(seconds)}</dd></div>
        <div><dt>В среднем за визит</dt><dd>${visits.length ? activeTime(Math.round(seconds / visits.length)) : '—'}</dd></div>
        <div><dt>Визиты с ошибками</dt><dd>${number(errors)}</dd></div>
      </dl>
      <p class="profile-last hint">Последний визит за период ${latest ? visitTimestamp(latest) : '—'}</p>
    </section>
    <section class="participant-sections" aria-labelledby="participant-sections-title">
      <div class="section-head"><h3 id="participant-sections-title">Время по разделам</h3><span>Активное время</span></div>
      ${sections.length ? `<ol>${sections.map(([section,duration]) => `<li><span>${safe(section)}</span><strong>${activeTime(duration)}</strong>
        <span class="track" aria-hidden="true"><span style="--pct:${percent(duration,seconds)}%"></span></span></li>`).join('')}</ol>` :
        '<p class="hint">В этом периоде нет активности.</p>'}
    </section>
    <section class="participant-first" aria-labelledby="participant-first-title">
      <h3 id="participant-first-title">Первое полезное действие</h3>
      ${first ? `<p>${safe(first.event.label)}</p><small class="subline">${safe(first.event.section)} · ${dayText(first.session.day)}</small>` :
        '<p class="hint">Пока нет полезных действий.</p>'}
    </section>
    <section class="participant-recent" aria-labelledby="participant-recent-title"><h3 id="participant-recent-title">Последние посещения</h3>
      ${visits.length ? `<ul>${visits.slice(0,5).map(visit => `<li>
        <button type="button" class="table-link" data-session="${visit.id}">${visitDate(visit)} <small class="mono">${visit.id}</small></button>
        <span>${activeTime(visit.activeSeconds)}</span></li>`).join('')}</ul>` : '<p class="hint">В этом периоде посещений нет.</p>'}
    </section>
    ${visits.length ? `<button class="primary" type="button" data-participant-visits="${id}">Показать визиты</button>` : ''}`);
}
function showSession(id) {
  const session = sessionIndex.get(id);
  if (!session) return;
  const result = outcomes[outcome(session)];
  present('Сессия ' + sessionLabel(id),`<p class="detail-meta"><span>${participantLabel(session.person.id)}</span><span>${dayText(session.day)} · ${formats.time.format(when(session.day,session.start))}</span>
    <span>${sources[session.person.source].label}</span><span>${devices[session.person.device]}</span></p>
    <button type="button" class="table-link" data-participant="${session.person.id}">Карточка ${safe(session.person.nickname)}</button>
    <p>${tag(result.title,result.style)}</p>
    <ol class="timeline" aria-label="События с начала сессии">${session.events.map(event => `<li class="${event.error ? 'fail' : ''}">
      <time datetime="PT${event.at}S">${timeOffset(event.at)}</time><div>${safe(event.label)}<small class="subline">${safe(event.section)}</small></div></li>`).join('')}</ol>
    <form class="dialog-form" data-note="${id}"><label>Внутренняя заметка<textarea name="note" rows="3" maxlength="500" placeholder="Например, проверить на телефоне">${safe(local.notes[id] || '')}</textarea></label>
    <button class="primary" type="submit">Сохранить заметку</button><p class="hint" data-saved aria-live="polite"></p></form>`);
}
function showIssue(code) {
  const group = groupErrors(dataset().records).find(item => item.code === code);
  if (!group) return;
  present(group.issue.title,`<p class="detail-meta"><span>${group.issue.section}</span><span>${number(group.count)} случаев</span><span>${number(group.unique)} пользователей</span></p>
    <p>${group.issue.advice}</p><button type="button" data-issue-sessions="${code}">Показать связанные сессии</button>`);
}
function showFeedback(id) {
  const item = feedbackIndex.get(id);
  if (!item) return;
  const statusOptions = Object.entries(statuses).map(([status,label]) => `<option value="${status}" ${status === getStatus(item) ? 'selected' : ''}>${label}</option>`).join('');
  present(item.title,`<p class="detail-meta"><span>${item.id}</span><span>${item.section}</span><span>${dayText(item.day)}</span></p>
    <p>${safe(item.body)}</p>
    ${item.session ? `<button type="button" data-session="${item.session}">Открыть приложенную сессию</button>` : ''}
    <form class="dialog-form" data-status="${id}"><label>Статус<select name="status">${statusOptions}</select></label>
      <button class="primary" type="submit">Сохранить статус</button></form>`);
}

function render() {
  chartObserver?.disconnect();
  if (route === 'support') {
    $('period-summary').textContent = 'Поддержка JOSPAT';
    const kind = new URLSearchParams(location.hash.split('?')[1]).get('kind');
    supportInbox(view,{present,dialog,safe,notify,kind});
    return;
  }
  if (!report) {
    $('period-summary').textContent = 'Данные недоступны';
    view.innerHTML = '<section class="panel"><p class="empty" role="alert">Не удалось загрузить аналитику. Обнови страницу, чтобы повторить.</p></section>';
    return;
  }
  const active = selection();
  const days = route === 'sessions' ? {participants:allDays,sessions:activityDays(),visits:sessionFilter.days}[sessionView] : 0;
  $('period-control').hidden = Boolean(days);
  const data = dataset(days);
  $('period-summary').textContent = dateRange(data.from,latestDay);
  $('reset-filters').hidden = Object.keys(defaults).every(key => (key === 'period' && days) || active[key] === defaults[key]);
  refreshBadges(days ? dataset() : data);
  ({overview,sessions:sessionsPage,errors:errorsPage,feedback:feedbackPage})[route](data);
}
function navigate() {
  if (location.hash === '#main') return;
  const [requested,query] = location.hash.slice(1).split('?');
  route = Object.hasOwn(routes,requested) ? requested : 'overview';
  const tab = new URLSearchParams(query).get('view');
  sessionView = ['sessions','visits'].includes(tab) ? tab : 'participants';
  const {title,intro} = routes[route];
  $('view-title').textContent = title;
  $('view-intro').textContent = intro;
  filters.hidden = route === 'support' || !report;
  $('environment-label').textContent = route === 'support' ? 'Входящие из приложения' : report ? 'Реальные данные' : 'Данные недоступны';
  document.title = title + ' · Модерация JOSPAT';
  for (const link of document.querySelectorAll('.sidebar nav a')) {
    if (link.hash === '#' + route) link.setAttribute('aria-current','page');
    else link.removeAttribute('aria-current');
  }
  render();
}
function openSegment(filter) {
  sessionFilter = {...sessionDefaults,...filter};
  if (dialog.open) dialog.close();
  const hash = '#sessions?view=visits';
  if (location.hash === hash) render();
  else location.hash = hash;
}
function selectActivityPeriod(period,id) {
  if (!Object.hasOwn(activityPeriods,period) || activityFilter.period === period) return;
  activityFilter.period = period;
  activityFilter.page = 1;
  if ($('activity-list')) render();
  if (id) showActivity(id);
  (id ? dialog : view).querySelector(`[data-activity-period="${period}"]`)?.focus({preventScroll:true});
}
$('source-filter').insertAdjacentHTML('beforeend',Object.entries(sources).map(([id,source]) => `<option value="${id}">${source.label}</option>`).join(''));
filters.addEventListener('submit',event => event.preventDefault());
function refreshFilters() {
  sessionFilter.page = participantFilter.page = activityFilter.page = 1;
  render();
}
filters.addEventListener('change',refreshFilters);
filters.addEventListener('reset',event => {
  event.preventDefault();
  for (const [name,value] of Object.entries(defaults)) filters.elements[name].value = value;
  refreshFilters();
});
view.addEventListener('input',event => {
  if (event.target.id === 'session-query') {
    sessionFilter.query = event.target.value;
    sessionFilter.page = 1;
    sessionRows();
  }
  if (event.target.id === 'participant-query') {
    participantFilter.query = event.target.value;
    participantFilter.page = 1;
    participantRows();
  }
  if (event.target.id === 'activity-query') {
    activityFilter.query = event.target.value;
    activityFilter.page = 1;
    activityRows();
  }
});
view.addEventListener('change',event => {
  if (event.target.id === 'session-outcome') {
    sessionFilter.outcome = event.target.value;
    sessionFilter.page = 1;
    sessionRows();
  }
  if (event.target.id === 'review-filter') {
    feedbackFilter = event.target.value;
    feedbackRows();
  }
});
function onClick(event) {
  const button = event.target.closest('button');
  if (!button) return;
  const action = button.dataset;
  if (button.hasAttribute('data-close')) dialog.close();
  if (action.session) showSession(action.session);
  if (action.participant) showParticipant(action.participant);
  if (action.activity) showActivity(action.activity);
  if (action.activityPeriod) selectActivityPeriod(action.activityPeriod,action.activityProfile);
  if (action.participantVisits) openSegment({person:action.participantVisits,days:activityDays()});
  if (button.hasAttribute('data-visit-feed')) openSegment({days:activityDays()});
  if (action.issue) showIssue(action.issue);
  if (action.review) showFeedback(action.review);
  if (action.stage) openSegment({stage:action.stage});
  if (action.issueSessions) openSegment({issue:action.issueSessions});
  if (button.id === 'clear-session-segment') openSegment({});
  if (action.page) {
    const [options,renderRows,listId] = {
      participants:[participantFilter,participantRows,'participant-list'],
      sessions:[activityFilter,activityRows,'activity-list'],
      visits:[sessionFilter,sessionRows,'session-list']
    }[sessionView];
    options.page += Number(action.page);
    renderRows();
    const list = $(listId);
    (list.querySelector(`button[data-page="${action.page}"]:not(:disabled)`) ||
      list.querySelector('button[data-page]:not(:disabled)'))?.focus({preventScroll:true});
  }
}
view.addEventListener('click',onClick);
dialog.addEventListener('click',onClick);
dialog.addEventListener('submit',event => {
  event.preventDefault();
  const form = event.target;
  if (form.dataset.note) {
    local.notes[form.dataset.note] = form.elements.note.value.trim();
    form.querySelector('[data-saved]').textContent = persist() ? 'Заметка сохранена в этом браузере.' : 'Заметка доступна до закрытия страницы.';
    if ($('session-list')) sessionRows();
  }
  if (form.dataset.status) {
    local.status[form.dataset.status] = form.elements.status.value;
    const saved = persist();
    dialog.close();
    if (route === 'feedback') feedbackRows();
    refreshBadges();
    notify(saved ? 'Статус сохранён в этом браузере.' : 'Статус изменён до закрытия страницы.');
  }
});
window.addEventListener('hashchange',() => {
  if (location.hash === '#main') return;
  navigate();
  window.scrollTo(0,0);
});
document.querySelector('.skip').addEventListener('click',event => {
  event.preventDefault();
  $('main').focus();
});
navigate();
