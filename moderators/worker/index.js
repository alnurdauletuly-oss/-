const requestId = /^[a-f0-9-]{36}$/;
function error(status) {
  return Response.json({error:'support-unavailable'},{status,headers:{'Cache-Control':'no-store'}});
}
async function supportProxy(request,env,url) {
  if (!request.headers.get('oai-authenticated-user-id')) return error(401);
  const nativeOrigin = env.JOSPAT_SUPPORT_ORIGIN;
  const base = nativeOrigin || env.SUPPORT_API_ORIGIN;
  const token = nativeOrigin ? env.JOSPAT_MODERATOR_ANALYTICS_TOKEN : env.SUPPORT_ADMIN_TOKEN;
  if (!base || !token) return error(503);
  let internal;
  try { internal = new URL(nativeOrigin ? '/api/support' : '/internal/reports',base); }
  catch { return error(503); }
  if (nativeOrigin && (internal.protocol !== 'https:' || internal.username || internal.password)) return error(503);
  const headers = {Authorization:'Bearer ' + token};
  let body;
  if (url.pathname === '/api/support' && request.method === 'GET') {
    for (const key of ['kind','status','before']) {
      const value = url.searchParams.get(key);
      if (value) internal.searchParams.set(key,value);
    }
  } else {
    const match = url.pathname.match(/^\/api\/support\/([^/]+)$/);
    if (!match || !requestId.test(match[1]) || request.method !== 'PATCH') return error(404);
    if (request.headers.get('origin') !== url.origin) return error(403);
    if (!request.headers.get('content-type')?.startsWith('application/json') ||
      Number(request.headers.get('content-length')) > 1000) return error(400);
    let fields;
    try { fields = await request.json(); } catch { return error(400); }
    if (!['new','work','closed'].includes(fields?.status)) return error(400);
    internal.pathname += '/' + match[1];
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify({status:fields.status});
  }
  try {
    const response = await fetch(internal,{method:request.method,headers,body,redirect:'error',signal:AbortSignal.timeout(8000)});
    const type = response.headers.get('content-type');
    if (!type?.startsWith('application/json')) return error(502);
    return new Response(response.body,{status:response.status,headers:{
      'Content-Type':type,'Cache-Control':'no-store','X-Content-Type-Options':'nosniff'
    }});
  } catch { return error(503); }
}
async function analyticsProxy(request,env) {
  const unavailable = status => Response.json({error:'analytics-unavailable'},{status,headers:{'Cache-Control':'no-store'}});
  if (!request.headers.get('oai-authenticated-user-id')) return unavailable(401);
  if (request.method !== 'GET') return unavailable(405);
  if (!env.JOSPAT_ANALYTICS_ORIGIN || !env.JOSPAT_MODERATOR_ANALYTICS_TOKEN) return unavailable(503);
  try {
    const origin = new URL(env.JOSPAT_ANALYTICS_ORIGIN);
    if (origin.protocol !== 'https:' || origin.username || origin.password) return unavailable(503);
    const response = await fetch(new URL('/api/moderator/analytics',origin),{
      headers:{Authorization:'Bearer ' + env.JOSPAT_MODERATOR_ANALYTICS_TOKEN},
      redirect:'error',signal:AbortSignal.timeout(8000)
    });
    if (!response.ok || !response.headers.get('content-type')?.startsWith('application/json')) return unavailable(502);
    return new Response(response.body,{headers:{'Content-Type':'application/json','Cache-Control':'no-store','X-Content-Type-Options':'nosniff'}});
  } catch { return unavailable(503); }
}
export default {
  async fetch(request,env) {
    const url = new URL(request.url);
    if (url.pathname === '/api/moderator/analytics') return analyticsProxy(request,env);
    if (url.pathname.startsWith('/api/support')) return supportProxy(request,env,url);
    if (!['GET','HEAD'].includes(request.method)) return new Response(null,{status:405});
    const name = url.pathname === '/' ? '/index.html' : url.pathname;
    if (!Object.hasOwn(assets,name)) return new Response('Не найдено',{status:404});
    const {type,base64} = assets[name];
    const body = request.method === 'HEAD' ? null : Uint8Array.from(atob(base64),character => character.charCodeAt(0));
    return new Response(body,{headers:{
      'Content-Type':type,'Cache-Control':'no-cache','X-Content-Type-Options':'nosniff'
    }});
  }
};
