// Same-origin pilot analytics. Only event categories, random browser IDs and timestamps leave the page.
(() => {
  'use strict';
  const site = document.currentScript.dataset.site;
  const endpoint = '/api/analytics/events';
  const key = 'jospat.analytics.';
  const sections = new Set('home tasks calendar habits goals focus notes journal mind analytics sections support'.split(' '));
  const now = Date.now;
  const newId = () => crypto.randomUUID();
  const isID = value => /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(value || '');
  const visitTimeout = 30 * 60 * 1000;
  const activeTimeout = 60 * 1000;
  const dayLength = 24 * 60 * 60 * 1000;
  const almatyOffset = 5 * 60 * 60 * 1000;
  function stored(type, name) { try { return window[type].getItem(key + name); } catch { return null; } }
  function write(type, name, value) { try { window[type].setItem(key + name, value); } catch {} }
  function remove(type, name) { try { window[type].removeItem(key + name); } catch {} }
  const restricted = navigator.globalPrivacyControl || navigator.doNotTrack === '1';
  const optedOut = () => restricted || stored('localStorage','off') === '1';

  const entryURL = new URL(location.href);
  const toggle = entryURL.searchParams.get('jospat-analytics');
  const join = entryURL.searchParams.get('jt');
  if (toggle === 'off' || toggle === 'on') write('localStorage','off',toggle === 'off' ? '1' : '0');
  if (toggle !== null || join !== null) {
    const displayURL = new URL(entryURL);
    displayURL.searchParams.delete('jospat-analytics');
    displayURL.searchParams.delete('jt');
    history.replaceState(history.state,'',displayURL);
  }
  if (optedOut()) {
    remove('localStorage','visitor');
    for (const name of ['queue','visit','seen','source']) remove('sessionStorage',name);
    return;
  }
  if (!crypto.randomUUID) return;

  function channel() {
    const tags = {ig:'instagram',instagram:'instagram',tg:'telegram',telegram:'telegram',tiktok:'tiktok',referral:'referral'};
    const utm = entryURL.searchParams.get('utm_source')?.toLowerCase();
    if (utm && Object.hasOwn(tags,utm)) return tags[utm];
    let host = '';
    try { host = new URL(document.referrer).hostname; } catch {}
    if (/(^|\.)instagram\.com$/.test(host)) return 'instagram';
    if (/(^|\.)(t\.me|telegram\.org)$/.test(host)) return 'telegram';
    if (/(^|\.)tiktok\.com$/.test(host)) return 'tiktok';
    return utm || (host && host !== location.hostname) ? 'other' : 'direct';
  }

  function currentSection() {
    if (site === 'landing') return 'landing';
    const [name,query] = location.hash.slice(1).split('?');
    if (name === 'habits' && new URLSearchParams(query).get('view') === 'avoidance') return 'avoidance';
    return !name ? 'home' : sections.has(name) ? name : 'other';
  }

  const device = /iPad|Tablet|Android(?!.*Mobile)/i.test(navigator.userAgent) ||
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1) ? 'tablet' :
    /Mobile|iPhone/i.test(navigator.userAgent) ? 'phone' : 'desktop';
  const storedVisitor = stored('localStorage','visitor');
  const visitor = isID(storedVisitor) ? storedVisitor : newId();
  write('localStorage','visitor',visitor);
  let visit = stored('sessionStorage','visit');
  let lastSeen = Number(stored('sessionStorage','seen'));
  let source = stored('sessionStorage','source') || channel();
  let section = currentSection();
  let queue = [];
  try {
    const pending = JSON.parse(stored('sessionStorage','queue') || '[]');
    if (Array.isArray(pending)) queue = pending.filter(event => event.occurred > now() - dayLength).slice(-100);
  } catch {}
  let busy = false, retryAt = 0, failures = 0;
  const persistQueue = () => write('sessionStorage','queue',JSON.stringify(queue));
  const post = events => fetch(endpoint, {
    method:'POST', credentials:'omit', referrerPolicy:'no-referrer',
    headers:{'Content-Type':'application/json'}, body:JSON.stringify({events}),
    keepalive:true, signal:AbortSignal.timeout(10000)
  });

  async function flush() {
    if (busy || now() < retryAt || optedOut()) return;
    queue = queue.filter(event => event.occurred > now() - dayLength);
    if (!queue.length) return;
    const batch = queue.slice(0,20);
    busy = true;
    try {
      const response = await post(batch);
      if (!response.ok && response.status !== 400) throw new Error('analytics unavailable');
      queue = queue.filter(event => !batch.includes(event));
      failures = 0;
      retryAt = 0;
      persistQueue();
    } catch {
      retryAt = now() + Math.min(60000,1000 * 2 ** Math.min(++failures,6));
    } finally {
      busy = false;
    }
    if (queue.length && now() >= retryAt) void flush();
  }

  function record(kind, seconds = 0, bridge = '') {
    if (optedOut()) return;
    const t = now();
    if (!isID(visit) || t - lastSeen >= visitTimeout ||
        Math.floor((t + almatyOffset) / dayLength) !== Math.floor((lastSeen + almatyOffset) / dayLength)) {
      visit = newId();
      source = channel();
      write('sessionStorage','visit',visit);
      write('sessionStorage','source',source);
    }
    lastSeen = t;
    write('sessionStorage','seen',String(t));
    queue.push({id:newId(),visitor,visit,site,section,kind,seconds,bridge,device,source,occurred:t});
    if (queue.length > 100) queue.shift();
    persistQueue();
    void flush();
  }

  let tick = now(), interaction = tick, remainder = 0;
  let foreground = !document.hidden && document.hasFocus();
  function account() {
    const end = now();
    if (foreground) remainder += Math.max(0,Math.min(end,interaction + activeTimeout) - tick);
    tick = end;
    const seconds = Math.min(60,Math.floor(remainder / 1000));
    if (seconds) {
      remainder -= seconds * 1000;
      record('active',seconds);
    }
  }

  function visibility() {
    account();
    foreground = !document.hidden && document.hasFocus();
    if (foreground) {
      interaction = now();
      if (interaction - lastSeen >= visitTimeout) record('arrive');
    }
  }

  for (const event of ['pointerdown','keydown','scroll','pointermove']) {
    window.addEventListener(event,() => {
      if (now() - interaction >= activeTimeout) {
        account();
        if (now() - lastSeen >= visitTimeout) record('arrive');
      }
      interaction = now();
    },{passive:true});
  }
  window.addEventListener('focus',visibility);
  window.addEventListener('blur',visibility);
  document.addEventListener('visibilitychange',visibility);
  window.addEventListener('pagehide',() => {
    account();
    const pending = queue.slice(-20);
    if (pending.length && !optedOut()) void post(pending).catch(() => {});
  });
  window.addEventListener('online',flush);
  setInterval(() => { account(); void flush(); },15000);
  record('arrive');

  if (site === 'app') {
    if (isID(join)) record('join',0,join);
    window.addEventListener('hashchange',() => {
      const next = currentSection();
      if (next !== section) {
        account();
        remainder = 0;
        section = next;
        record('view');
      }
    });
    const actions = new Map([
      ['task_created', data => (data.tasks || []).map(task => task.id)],
      ['habit_done', data => (data.habits || []).flatMap(habit => habit.done.map(day => habit.id + ':' + day))],
      ['goal_created', data => (data.goals || []).map(goal => goal.id)],
      ['focus_finished', data => (data.focusSessions || []).map(session => session.id)]
    ]);
    const identifiers = data => new Map([...actions].map(([kind,extract]) => [kind,new Set(extract(data))]));
    let savedState;
    let lastSaveError = 0;
    window.jospatAnalytics = {
      workspaceLoaded(data) { savedState = identifiers(data); },
      workspaceSaved(data) {
        const next = identifiers(data);
        if (savedState) {
          for (const [kind, ids] of next) {
            const before = savedState.get(kind);
            for (const id of ids) if (!before.has(id)) record(kind);
          }
        }
        savedState = next;
      },
      saveError() {
        if (now() - lastSaveError < 60000) return;
        lastSaveError = now();
        record('save_error');
      }
    };
  } else {
    function handoff(event) {
      const link = event.target.closest?.('a[href]');
      if (!link || (event.type === 'auxclick' && event.button !== 1)) return;
      const target = new URL(link.href);
      if (target.origin !== location.origin || target.pathname !== '/' || target.hash !== '#home') return;
      const original = link.getAttribute('href');
      const bridge = newId();
      target.searchParams.set('jt',bridge);
      link.href = target.href;
      record('launch',0,bridge);
      setTimeout(() => { if (link.href === target.href) link.setAttribute('href',original); },0);
    }
    document.addEventListener('click',handoff,true);
    document.addEventListener('auxclick',handoff,true);
  }

  let lastError = 0;
  window.addEventListener('error',event => {
    if (event instanceof ErrorEvent && now() - lastError > 60000) {
      lastError = now();
      record('runtime_error');
    }
  });
})();
