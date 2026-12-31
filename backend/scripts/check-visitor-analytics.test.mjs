import test from 'node:test';
import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import vm from 'node:vm';

const script = await readFile(new URL('../../visitor-analytics.js',import.meta.url),'utf8');
const settle = () => new Promise(resolve => setImmediate(resolve));
const events = () => new Map();
const listen = handlers => (name,fn) => handlers.set(name,[...(handlers.get(name) ?? []),fn]);
const emit = (handlers,name,event) => (handlers.get(name) ?? []).forEach(handler=>handler(event));

function browser() {
  let at = Date.parse('2026-12-30T10:00:00+05:00');
  let sequence = 0;
  const saved = {localStorage:new Map(),sessionStorage:new Map()};
  const network = [];
  function page(address,site) {
    const clockCallbacks = [];
    const windowEvents = events(),documentEvents = events();
    const location = new URL(address);
    const document = {currentScript:{dataset:{site}},referrer:'',hidden:false,
      hasFocus:()=>!document.hidden,addEventListener:listen(documentEvents)};
    const window = {addEventListener:listen(windowEvents)};
    for (const [type,items] of Object.entries(saved)) window[type] = {
      getItem:name=>items.get(name) ?? null,setItem:(name,value)=>items.set(name,value),removeItem:name=>items.delete(name)
    };
    vm.runInNewContext(script,{
      window,document,location,navigator:{userAgent:'Desktop'},history:{state:null,replaceState:()=>{}},
      URL,URLSearchParams,Date:{now:()=>at},AbortSignal,crypto:{randomUUID:()=>`a0000000-0000-4000-8000-${String(++sequence).padStart(12,'0')}`},
      fetch:async (_endpoint,options)=>{
        network.push(...JSON.parse(options.body).events);
        return {ok:true};
      },
      setTimeout:()=>{},setInterval:fn=>clockCallbacks.push(fn)
    });
    return {
      window,
      async tick(seconds) { at+=seconds*1000; clockCallbacks.forEach(fn=>fn()); await settle(); },
      async hidden(value) {
        document.hidden=value;
        emit(documentEvents,'visibilitychange');
        await settle();
      },
      async clickCTA() {
        const a = {href:'https://pilot.test/?entry=landing#home',getAttribute:()=>a.href};
        emit(documentEvents,'click',{target:{closest:()=>a}});
        await settle();
        return a.href;
      },
      async section(name) { location.hash='#'+name; emit(windowEvents,'hashchange'); await settle(); }
    };
  }
  return {page,network};
}

for (const source of ['telegram','whatsapp','referral']) {
  test(source+' persists on the product and after authentication', async () => {
    const b = browser();
    const landing = b.page('https://pilot.test/landing/?utm_source='+source,'landing');
    await landing.tick(2);
    const url = await landing.clickCTA();
    assert.equal(new URL(url).searchParams.get('utm_source'),source);
    const app = b.page(url,'app');
    await settle();
    const appArrive = b.network.find(e=>e.site==='app' && e.kind==='arrive');
    assert.equal(appArrive.source,source);
    assert.equal(app.window.jospatAnalytics.context().split(':')[2],source);
    app.window.jospatAnalytics.workspaceLoaded({tasks:[],events:[]},'account-local-only');
    await settle();
    const accountReady = b.network.find(e=>e.kind==='ready_with_account');
    assert.equal(accountReady.signedIn,true);
    assert.equal(accountReady.visit,appArrive.visit);
    assert.equal(accountReady.source,source);
    assert.ok(!Object.hasOwn(accountReady,'account'));
  });
}

test('a hidden tab adds zero active seconds; reload preserves browser and visit', async () => {
  const b = browser();
  const address = 'https://pilot.test/#tasks';
  const app = b.page(address,'app');
  await app.tick(10);
  await app.hidden(true);
  await app.tick(120);
  assert.equal(b.network.filter(e=>e.kind==='active').reduce((sum,e)=>sum+e.seconds,0),10);
  await app.hidden(false);
  await app.tick(4);
  assert.equal(b.network.filter(e=>e.kind==='active').reduce((sum,e)=>sum+e.seconds,0),14);
  const reloaded = b.page(address,'app');
  await reloaded.tick(3);
  const [before,after] = b.network.filter(e=>e.kind==='arrive');
  assert.equal(before.visitor,after.visitor);
  assert.equal(before.visit,after.visit);
  assert.equal(b.network.filter(e=>e.kind==='active').reduce((sum,e)=>sum+e.seconds,0),17);
  assert.equal(new Set(b.network.map(e=>e.id)).size,b.network.length);
});

test('creator preserves source, campaign and content in product without an account identifier',async () => {
  const b=browser();
  const landing=b.page('https://pilot.test/landing/?utm_source=author_1&utm_medium=creator&utm_campaign=winter&utm_content=clip_1','landing');
  await landing.tick(2);
  const url=await landing.clickCTA();
  assert.equal(new URL(url).searchParams.get('utm_campaign'),'winter');
  assert.equal(new URL(url).searchParams.get('utm_content'),'clip_1');
  const app=b.page(url,'app');
  await settle();
  app.window.jospatAnalytics.workspaceLoaded({tasks:[],events:[]},'only-local');
  await settle();
  const row=b.network.find(e=>e.kind==='ready_with_account');
  assert.deepEqual([row.source,row.utmSource,row.utmCampaign,row.utmContent],['creator','author_1','winter','clip_1']);
  assert.ok(!Object.hasOwn(row,'account'));
});
