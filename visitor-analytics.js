// Same-origin pilot analytics. Event categories, opaque browser IDs and bounded campaign tags leave the page.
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
    for (const name of ['queue','visit','seen','source','owner','utm']) remove('sessionStorage',name);
    return;
  }
  if (!crypto.randomUUID) return;

  const utmFields = {utmSource:'utm_source',utmCampaign:'utm_campaign',utmContent:'utm_content'};
  const campaignTag = value => /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(value || '') ? value : '';
  const readTags = value => Object.fromEntries(Object.keys(utmFields).flatMap(key => {
    const slug = campaignTag(value[key]);
    return slug ? [[key,slug]] : [];
  }));
  const entryTags = readTags(Object.fromEntries(Object.entries(utmFields).map(([key,param]) =>
    [key,entryURL.searchParams.get(param)])));
  const explicitCreator = entryURL.searchParams.get('utm_medium')?.toLowerCase() === 'creator' || entryTags.utmSource?.toLowerCase() === 'creator';
  function channel() {
    if (explicitCreator) return 'creator';
    const tags = {ig:'instagram',instagram:'instagram',tg:'telegram',telegram:'telegram',tiktok:'tiktok',whatsapp:'whatsapp',wa:'whatsapp',referral:'referral',recommendation:'referral'};
    const utm = entryTags.utmSource?.toLowerCase();
    if (utm && Object.hasOwn(tags,utm)) return tags[utm];
    let host = '';
    try { host = new URL(document.referrer).hostname; } catch {}
    if (/(^|\.)instagram\.com$/.test(host)) return 'instagram';
    if (/(^|\.)(t\.me|telegram\.org)$/.test(host)) return 'telegram';
    if (/(^|\.)(wa\.me|whatsapp\.com)$/.test(host)) return 'whatsapp';
    if (/(^|\.)tiktok\.com$/.test(host)) return 'tiktok';
    if (utm) return 'other';
    return host && host !== location.hostname ? 'referral' : 'direct';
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
  let utm = entryTags;
  try { utm = readTags(JSON.parse(stored('sessionStorage','utm') || 'null') ?? entryTags); } catch {}
  if (site === 'landing' && (explicitCreator || Object.keys(entryTags).length) &&
      (channel() !== source || JSON.stringify(utm) !== JSON.stringify(entryTags))) {
    source = channel();
    visit = null;
  }
  let section = currentSection();
  let queue = [];
  try {
    const pending = JSON.parse(stored('sessionStorage','queue') || '[]');
    if (Array.isArray(pending)) queue = pending.filter(event => event.occurred > now() - dayLength).slice(-100);
  } catch {}
  let signedIn = false;
  let queueOwner = stored('sessionStorage','owner');
  let readyRecorded = false;
  let busy = false, retryAt = 0, failures = 0;
  const persistQueue = () => write('sessionStorage','queue',JSON.stringify(queue));
  const post = events => fetch(endpoint, {
    method:'POST', credentials:'same-origin', referrerPolicy:'no-referrer',
    headers:{'Content-Type':'application/json'}, body:JSON.stringify({events}),
    keepalive:true, signal:AbortSignal.timeout(10000)
  });

  async function flush() {
    if (busy || now() < retryAt || optedOut()) return;
    queue = queue.filter(event => event.occurred > now() - dayLength);
    if (!queue.length) return;
    const batch = queue.filter(event => !event.signedIn || signedIn).slice(0,20);
    if (!batch.length) return;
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
    if (queue.some(event => !event.signedIn || signedIn) && now() >= retryAt) void flush();
  }

  function ensureVisit(t) {
    if (!isID(visit) || t - lastSeen >= visitTimeout ||
        Math.floor((t + almatyOffset) / dayLength) !== Math.floor((lastSeen + almatyOffset) / dayLength)) {
      visit = newId();
      source = channel();
      utm = entryTags;
      write('sessionStorage','utm',JSON.stringify(utm));
      write('sessionStorage','visit',visit);
      write('sessionStorage','source',source);
    }
    lastSeen = Math.max(t,lastSeen || 0);
    write('sessionStorage','seen',String(lastSeen));
  }

  function context() {
    if (optedOut()) return '';
    ensureVisit(now());
    return [visitor,visit,source,device].join(':');
  }

  function record(kind, seconds = 0, bridge = '', t = now()) {
    if (optedOut()) return;
    ensureVisit(t);
    queue.push({id:newId(),visitor,visit,site,section,kind,seconds,bridge,device,source,occurred:t,...utm,
      ...(signedIn ? {signedIn:true} : {})});
    if (queue.length > 100) queue.shift();
    persistQueue();
    void flush();
  }

  let tick = now(), interaction = tick;
  let foreground = !document.hidden && document.hasFocus();
  function account() {
    const end = now();
    const activeEnd = Math.min(end,interaction + activeTimeout);
    const seconds = foreground ? Math.min(15,Math.max(0,Math.floor((activeEnd-tick)/1000))) : 0;
    tick = end;
    if (seconds) record('active',seconds,'',activeEnd);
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
    const pending = queue.filter(event => !event.signedIn || signedIn).slice(-20);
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
        section = next;
        record('view');
      }
    });
    const actions = new Map([
      ['task_created', data => (data.tasks || []).map(task => task.id)],
      ['habit_done', data => (data.habits || []).flatMap(habit => habit.done.map(day => habit.id + ':' + day))],
      ['goal_created', data => (data.goals || []).map(goal => goal.id)],
      ['focus_finished', data => (data.focusSessions || []).map(session => session.id)],
      ['calendar_saved', data => (data.events || []).map(event => event.id)],
      ['mind_saved', data => (data.maps || []).map(map => map.id)]
    ]);
    const identifiers = data => new Map([...actions].map(([kind,extract]) => [kind,new Set(extract(data))]));
    let savedState;
    let lastSaveError = 0;
    window.jospatAnalytics = {
      context,
      workspaceLoaded(data,account) {
        if (!account) return;
        if (queueOwner !== account) {
          queue = queue.filter(event => !event.signedIn);
          queueOwner = account;
          write('sessionStorage','owner',account);
          persistQueue();
        }
        signedIn = true;
        if (!readyRecorded) {
          record('ready_with_account');
          readyRecorded = true;
        }
        savedState = identifiers(data);
      },
      signedOut() {
        signedIn = readyRecorded = false;
        queue = queue.filter(event => !event.signedIn);
        queueOwner = null;
        remove('sessionStorage','owner');
        persistQueue();
      },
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
      account();
      const bridge = newId();
      target.searchParams.set('jt',bridge);
      for (const [field,param] of Object.entries(utmFields)) {
        if (utm[field]) target.searchParams.set(param,utm[field]);
      }
      if (source === 'creator') target.searchParams.set('utm_medium','creator');
      if (source !== 'direct' && !utm.utmSource) target.searchParams.set('utm_source',source);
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
