// Shared by the independent landing and app deployments. No form values or URLs are sent.
(() => {
  'use strict';
  const site = document.currentScript.dataset.site;
  const appOrigin = 'https://alnurdauletuly-oss.github.io';
  const endpoint = 'https://jospat-support-api.workspace-958129.chatgpt.site/events';
  const key = 'jospat.analytics.';
  const sections = new Set('home tasks calendar habits goals focus notes journal mind analytics sections support'.split(' '));
  const now = Date.now;
  const newId = () => crypto.randomUUID();
  const button = document.querySelector('[data-analytics-toggle]');
  function stored(type,name) { try { return window[type].getItem(key+name); } catch { return null; } }
  function write(type,name,value) { try { window[type].setItem(key+name,value); } catch {} }
  const restricted = navigator.globalPrivacyControl || navigator.doNotTrack === '1';
  const optedOut = () => restricted || stored('localStorage','off') === '1';
  const url = new URL(location.href);
  const join = url.searchParams.get('jt');
  if (join) {
    url.searchParams.delete('jt');
    history.replaceState(history.state,'',url);
  }
  if (button) {
    button.textContent = optedOut() ? 'Аналитика выключена' : 'Отключить аналитику';
    button.disabled = Boolean(restricted);
    button.addEventListener('click',()=>{
      write('localStorage','off',optedOut() ? '0' : '1');
      write('sessionStorage','queue','[]');
      location.reload();
    });
  }
  if (optedOut() || !crypto.randomUUID) return;
  function channel() {
    const tags = {ig:'instagram',instagram:'instagram',tg:'telegram',telegram:'telegram',tiktok:'tiktok',referral:'referral'};
    const utm = url.searchParams.get('utm_source')?.toLowerCase();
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
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints>1) ? 'tablet' :
    /Mobile|iPhone/i.test(navigator.userAgent) ? 'phone' : 'desktop';
  const visitor = stored('localStorage','visitor') || newId();
  write('localStorage','visitor',visitor);
  const source = channel();
  let visit = join && site==='app' ? null : stored('sessionStorage','visit');
  let lastSeen = Number(stored('sessionStorage','seen'));
  let section = currentSection();
  let queue = [];
  try {
    const pending = JSON.parse(stored('sessionStorage','queue') || '[]');
    if (Array.isArray(pending)) queue = pending.filter(e=>e.occurred>now()-86300000).slice(-100);
  } catch {}
  let busy = false, retryAt = 0, failures = 0;
  const persistQueue = () => write('sessionStorage','queue',JSON.stringify(queue));
  async function flush() {
    if (!queue.length || busy || now()<retryAt || optedOut()) return;
    const batch = queue.slice(0,20);
    busy = true;
    try {
      const res = await fetch(endpoint,{method:'POST',mode:'cors',credentials:'omit',referrerPolicy:'no-referrer',
        headers:{'Content-Type':'application/json'},body:JSON.stringify({events:batch}),keepalive:true,signal:AbortSignal.timeout(10000)});
      if (!res.ok && res.status !== 400) throw Error();
      queue = queue.filter(e=>!batch.includes(e));
      failures = 0;
      persistQueue();
    } catch { retryAt = now()+Math.min(60000,1000*2**Math.min(++failures,6)); }
    finally { busy=false; }
    if (queue.length && now()>=retryAt) void flush();
  }
  function record(kind,seconds=0,bridge='') {
    if (optedOut()) return;
    const t = now();
    // A visit ends after 30 minutes of inactivity or at local midnight in Almaty.
    if (!visit || t-lastSeen>=1800000 || Math.floor((t+18000000)/86400000)!==Math.floor((lastSeen+18000000)/86400000)) {
      visit=newId();
      write('sessionStorage','visit',visit);
    }
    lastSeen=t;
    write('sessionStorage','seen',String(t));
    queue.push({id:newId(),visitor,visit,site,section,kind,seconds,bridge,device,source,occurred:t});
    if (queue.length>100) queue.shift();
    persistQueue();
    void flush();
  }
  let tick = now(), interaction = tick, remainder = 0;
  let foreground = !document.hidden && document.hasFocus();
  function account() {
    const end = now();
    if (foreground) remainder += Math.max(0,Math.min(end,interaction+60000)-tick);
    tick=end;
    const seconds=Math.min(60,Math.floor(remainder/1000));
    if (seconds) { remainder%=1000; record('active',seconds); }
  }
  function visibility() {
    account();
    foreground=!document.hidden && document.hasFocus();
    if (foreground) { interaction=now(); if (interaction-lastSeen>=1800000) record('arrive'); }
  }
  for (const event of ['pointerdown','keydown','scroll','pointermove']) {
    window.addEventListener(event,()=>{
      if (now()-interaction>=60000) {
        account();
        if (now()-lastSeen>=1800000) record('arrive');
      }
      interaction=now();
    },{passive:true});
  }
  window.addEventListener('focus',visibility);
  window.addEventListener('blur',visibility);
  document.addEventListener('visibilitychange',visibility);
  window.addEventListener('pagehide',()=>{
    account();
    if (queue.length && !optedOut()) void fetch(endpoint,{method:'POST',credentials:'omit',referrerPolicy:'no-referrer',
      headers:{'Content-Type':'application/json'},body:JSON.stringify({events:queue.slice(-20)}),keepalive:true}).catch(()=>{});
  });
  window.addEventListener('online',flush);
  setInterval(()=>{account();void flush();},15000);
  record('arrive');
  if (site==='app' && /^[a-f0-9-]{36}$/.test(join || '')) record('join',0,join);
  if (site==='app') {
    window.addEventListener('hashchange',()=>{
      const next = currentSection();
      if (next!==section) {account();remainder=0;section=next;record('view');}
    });
    window.addEventListener('jospat:action',event=>{
      if (['task_created','habit_done','goal_created','focus_finished','save_error'].includes(event.detail)) record(event.detail);
    });
  } else {
    function handoff(event) {
      const a=event.target.closest?.('a[href]');
      if (!a || (event.type==='auxclick' && event.button!==1)) return;
      const target=new URL(a.href);
      if (target.origin!==appOrigin || target.pathname!=='/-/') return;
      const original=a.href, bridge=newId();
      target.searchParams.set('jt',bridge);
      a.href=target.href;
      record('launch',0,bridge);
      setTimeout(()=>{ if (a.href===target.href) a.href=original; },0);
    }
    document.addEventListener('click',handoff,true);
    document.addEventListener('auxclick',handoff,true);
  }
  let lastError=0;
  window.addEventListener('error',event=>{
    if (event instanceof ErrorEvent && now()-lastError>60000) { lastError=now();record('runtime_error'); }
  });
})();
