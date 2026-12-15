import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const [edgePath, scratch, port] = process.argv.slice(2);
const origin = 'http://127.0.0.1:' + port;
const taskName = 'Local preview check task';
const credentials = {email:'preview-check@example.test', password:'Local preview check password'};
const profile = join(scratch, 'edge');

async function waitFor(check, description) {
  for (let attempt = 0; attempt < 160; attempt++) {
    const value = await check();
    if (value) return value;
    await delay(100);
  }
  throw new Error('Timed out waiting for ' + description);
}

await waitFor(async () => {
  try {
    const response = await fetch(origin + '/healthz', {signal:AbortSignal.timeout(1000)});
    return response.ok && (await response.json()).status === 'ok';
  } catch { return false; }
}, 'preview health check');

const browser = spawn(edgePath, [
  '--headless=new', '--remote-debugging-port=0', '--remote-debugging-address=127.0.0.1',
  '--disable-extensions', '--disable-background-networking', '--no-first-run',
  '--enable-unsafe-swiftshader', '--user-data-dir=' + profile, 'about:blank'
], {stdio:'ignore', windowsHide:true});

const browserExited = new Promise(resolve => {
  browser.once('exit', resolve);
  browser.once('error', resolve);
});
let socket;
let messageID = 0;
const replies = new Map();
const browserErrors = [];
let emulateGoogle = false;

function send(method, params = {}) {
  return new Promise((resolve, reject) => {
    const id = ++messageID;
    replies.set(id, {resolve, reject});
    socket.send(JSON.stringify({id, method, params}));
  });
}

async function evaluate(expression) {
  const result = await send('Runtime.evaluate', {expression, awaitPromise:true, returnByValue:true});
  if (result.exceptionDetails) {
    throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text);
  }
  return result.result.value;
}

function browserPost(path, body) {
  return evaluate(`(async () => {
    const response = await fetch(${JSON.stringify(path)}, {
      method:'POST', headers:{'Content-Type':'application/json'}, body:${JSON.stringify(JSON.stringify(body))}
    });
    return {status:response.status, body:await response.text()};
  })()`);
}

function submit(form, fields) {
  return evaluate(`(() => {
    const form = document.querySelector(${JSON.stringify(form)});
    for (const [name,value] of Object.entries(${JSON.stringify(fields)})) form.elements[name].value = value;
    form.requestSubmit();
  })()`);
}

try {
  const devTools = await waitFor(async () => {
    try {
      const file = await readFile(join(profile,'DevToolsActivePort'),'utf8');
      const debugPort = Number(file.split(/\r?\n/)[0]);
      if (!Number.isInteger(debugPort) || debugPort < 1 || debugPort > 65535) return null;
      const tabs = await (await fetch('http://127.0.0.1:' + debugPort + '/json/list')).json();
      return tabs.find(tab => tab.type === 'page')?.webSocketDebuggerUrl;
    } catch { return null; }
  }, 'temporary Edge profile');

  socket = new WebSocket(devTools);
  await new Promise((resolve, reject) => { socket.onopen = resolve; socket.onerror = reject; });
  socket.onclose = () => {
    for (const reply of replies.values()) reply.reject(new Error('Edge closed the debugging connection.'));
    replies.clear();
  };
  socket.onmessage = ({data}) => {
    const message = JSON.parse(data);
    if (message.method === 'Runtime.exceptionThrown') {
      browserErrors.push(message.params.exceptionDetails.exception?.description || message.params.exceptionDetails.text);
    }
    if (message.method === 'Fetch.requestPaused') {
      const {requestId, request} = message.params;
      const url = new URL(request.url);
      const local = url.origin === origin;
      if (local && emulateGoogle && url.pathname === '/api/auth/providers') {
        void send('Fetch.fulfillRequest', {requestId, responseCode:200,
          responseHeaders:[{name:'Content-Type', value:'application/json'}],
          body:Buffer.from('{"google":true}').toString('base64')}).catch(error => browserErrors.push(error.message));
        return;
      }
      if (local && emulateGoogle && url.pathname === '/api/auth/google/start') {
        void send('Fetch.fulfillRequest', {requestId, responseCode:303,
          responseHeaders:[{name:'Location', value:'/?google=cancelled#home'}]}).catch(error => browserErrors.push(error.message));
        return;
      }
      const method = local ? 'Fetch.continueRequest' : 'Fetch.failRequest';
      const params = local ? {requestId} : {requestId,errorReason:'BlockedByClient'};
      void send(method,params).catch(error => browserErrors.push(error.message));
    }
    const reply = replies.get(message.id);
    if (!reply) return;
    replies.delete(message.id);
    if (message.error) reply.reject(new Error(message.error.message));
    else reply.resolve(message.result);
  };
  await send('Runtime.enable');
  await send('Page.enable');
  await send('Fetch.enable', {patterns:[{urlPattern:'http://*'}, {urlPattern:'https://*'}]});
  await send('Page.bringToFront');

  await send('Page.navigate', {url:origin + '/moderators/'});
  await waitFor(() => evaluate("document.querySelector('.metric strong')?.textContent==='0'"), 'empty moderator dashboard');
  assert.deepEqual(await (await fetch(origin + '/api/auth/providers')).json(), {google:false});
  emulateGoogle = true;
  await send('Page.navigate', {url:origin + '/landing/?utm_source=tg'});
  await waitFor(() => evaluate(`(() => {
    const workspaceLink = Array.from(document.querySelectorAll('#root a[href]')).find(link => {
      const target = new URL(link.href);
      return target.origin === location.origin && target.pathname === '/' && target.hash === '#home' &&
        target.searchParams.get('entry') === 'landing';
    });
    if (!workspaceLink) return false;
    workspaceLink.click();
    return true;
  })()`), 'same-origin workspace link on the landing page');
  await waitFor(() => evaluate("location.hash==='#home' && document.querySelector('[data-workspace-google]')?.textContent==='Зарегистрироваться через Google'"), 'Google registration after opening the workspace from the landing page');
  await evaluate("document.querySelector('[data-workspace-auth-mode=login]').click()");
  assert.equal(await evaluate("document.querySelector('[data-workspace-google]')?.textContent"), 'Войти через Google');
  await evaluate("document.querySelector('[data-workspace-auth-mode=register]').click()");
  await evaluate("document.querySelector('[data-workspace-google]').click()");
  await waitFor(() => evaluate("location.search==='' && document.querySelector('[data-workspace-auth] [role=status]')?.textContent==='Вход через Google отменён.'"), 'return to workspace after cancelling Google login');
  emulateGoogle = false;

  assert.equal((await browserPost('/api/auth/register', credentials)).status, 201);
  const token = await waitFor(async () => {
    const log = await readFile(join(scratch,'preview.log'),'utf8');
    return log.match(/local auth code: ([\w-]+)/)?.[1];
  }, 'verification code in local console');
  assert.equal((await browserPost('/api/auth/verify-email', {token,password:credentials.password})).status, 204);
  await submit('[data-workspace-auth]', credentials);
  await waitFor(() => evaluate("document.getElementById('account-name')?.textContent==='preview-check'"), 'successful login');

  await evaluate("location.hash='tasks'; true");
  await waitFor(() => evaluate("document.getElementById('primary')?.textContent.includes('Задача')"), 'planner');
  await evaluate("document.getElementById('primary').click()");
  await waitFor(() => evaluate("!!document.querySelector('[data-quick-task]')"), 'task form');
  await submit('[data-quick-task]', {name:taskName});
  await waitFor(() => evaluate(`(async () => {
    const workspace = await (await fetch('/api/workspace')).json();
    return workspace.tasks?.some(task=>task.name===${JSON.stringify(taskName)});
  })()`), 'saved task');
  await send('Page.reload');
  await waitFor(() => evaluate(`document.getElementById('view')?.textContent.includes(${JSON.stringify(taskName)})`), 'task after reload');

  const backup = {format:'jospat-backup', version:1, data:{events:[], tasks:[
    {id:'check-imported-task', name:'Imported test task', date:'2099-12-01', done:false}
  ]}};
  const first = await browserPost('/api/import/jospat', backup);
  assert.equal(first.status,200);
  assert.deepEqual(JSON.parse(first.body).tasks,{created:1,skipped:0});
  const second = await browserPost('/api/import/jospat', backup);
  assert.equal(second.status,200);
  assert.deepEqual(JSON.parse(second.body).tasks,{created:0,skipped:1});
  assert.equal(await evaluate("(async()=> (await(await fetch('/api/workspace')).json()).tasks.filter(task=>task.id==='check-imported-task').length)()"),1);

  await waitFor(() => evaluate("(async()=> (await(await fetch('/api/moderator/analytics')).json()).people?.some(person=>person.landing && person.opened && person.activated))()"), 'analytics for the landing and saved task');
  await send('Page.navigate', {url:origin + '/moderators/'});
  await waitFor(() => evaluate("document.getElementById('environment-label')?.textContent==='Реальные данные'"), 'moderator report');
  assert.deepEqual(await evaluate("Array.from(document.querySelectorAll('.metric strong')).slice(0,3).map(metric=>metric.textContent)"), ['1','1','1']);
  await evaluate("document.querySelector('[data-stage=activated]').click()");
  await waitFor(() => evaluate("!!document.querySelector('[data-session]')"), 'activated session');
  await evaluate("document.querySelector('[data-session]').click()");
  await waitFor(() => evaluate("document.querySelector('dialog[open]')?.textContent.includes('Создал задачу')"), 'task action in the session');

  const reports = [
    {kind:'bug', subject:'Local bug report', route:'#errors'},
    {kind:'question', subject:'Local question report', route:'#support'},
    {kind:'idea', subject:'Local proposal report', route:'#feedback'}
  ];
  await send('Page.navigate', {url:origin + '/#support'});
  for (const report of reports) {
    await waitFor(() => evaluate("!!document.getElementById('support-form')"), 'support form');
    await submit('#support-form', {kind:report.kind, subject:report.subject, message:'A test message stored in temporary PostgreSQL.'});
    await waitFor(() => evaluate("document.getElementById('support-status')?.textContent==='Обращение отправлено.'"), 'saved support report');
  }
  await send('Page.navigate', {url:origin + '/moderators/'});
  for (const report of reports) {
    await evaluate(`location.hash=${JSON.stringify(report.route)}; true`);
    const subjects = await waitFor(() => evaluate(`(() => {
      const entries = Array.from(document.querySelectorAll('[data-inbox-open]'), button => button.textContent);
      return entries.includes(${JSON.stringify(report.subject)}) && entries;
    })()`), 'filtered moderator inbox for ' + report.kind);
    assert.deepEqual(subjects, [report.subject]);
  }
  await evaluate("document.querySelector('[data-inbox-open]').click()");
  await submit('.inbox-form', {status:'closed'});
  await waitFor(() => evaluate("!document.querySelector('dialog[open]') && document.querySelector('.inbox-list .tag')?.textContent==='Закрыто'"), 'updated moderation status');
  assert.deepEqual(browserErrors, []);
  console.log('PASS: registration and login, task after reload, idempotent import, and real moderator dashboard.');
  console.log('PASS: support form, separate bug/question/proposal inboxes, and moderation status.');
} finally {
  if (socket?.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({id:++messageID,method:'Browser.close'}));
  }
  const exited = await Promise.race([browserExited.then(() => true),delay(4000, false, {ref:false})]);
  if (!exited && browser.pid) {
    spawnSync('taskkill.exe', ['/PID', String(browser.pid), '/T', '/F'], {stdio:'ignore', windowsHide:true});
    await Promise.race([browserExited, delay(2000, undefined, {ref:false})]);
  }
  socket?.close();
}
