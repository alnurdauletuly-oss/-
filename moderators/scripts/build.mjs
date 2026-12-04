import {mkdir,readFile,writeFile} from 'node:fs/promises';

const types = {
  'index.html':'text/html; charset=utf-8',
  'styles.css':'text/css; charset=utf-8',
  'app.js':'text/javascript; charset=utf-8',
  'analytics-data.js':'text/javascript; charset=utf-8',
  'inbox.js':'text/javascript; charset=utf-8',
  'assets/orbit.webp':'image/webp'
};
const assets = {};
for (const [name,type] of Object.entries(types)) {
  const content = await readFile('public/' + name);
  assets['/' + name] = {type,base64:content.toString('base64')};
}
const worker = await readFile('worker/index.js','utf8');
await mkdir('dist/server',{recursive:true});
await writeFile('dist/server/index.js','const assets = ' + JSON.stringify(assets) + ';\n' + worker);
