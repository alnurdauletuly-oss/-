// Attachment export uses the existing GitHub Pages IndexedDB store.
const workspaceAPI = {enabled:false};
(() => {
  const landing = /\/landing(?:\/|$)/.test(location.pathname);
  const target = landing ? 'https://jospat-landing.vercel.app/' : 'https://jospat.khissab.com/app/';
  const next = target + location.search + location.hash;
  const link = document.getElementById('continue');
  link.href = next;

  let data;
  if (!landing) {
    try { data = JSON.parse(localStorage.getItem('jospat.core.v1')); }
    catch { data = null; }
  }
  if (!data || !Array.isArray(data.habits) || !Array.isArray(data.tasks)) {
    location.replace(next);
    return;
  }

  document.getElementById('recovery').hidden = false;
  const button = document.getElementById('export');
  button.onclick = async () => {
    const status = document.getElementById('status');
    button.disabled = true;
    try {
      const now = new Date();
      const noteFiles = await exportNoteFiles(data.notes || []);
      const copy = {format:'jospat-backup',version:1,migration:'github-pages',createdAt:now.toISOString(),data,noteFiles};
      const url = URL.createObjectURL(new Blob([JSON.stringify(copy)],{type:'application/json'}));
      const download = document.createElement('a');
      download.href = url;
      download.download = 'jospat-perenos.json';
      download.click();
      setTimeout(() => URL.revokeObjectURL(url),60000);
      status.textContent = 'Файл готов. Теперь открой JOSPAT и загрузи его в «Мои данные».';
    } catch {
      status.textContent = 'Не удалось скачать все записи. Открой этот адрес в том браузере, где создавал заметки.';
    } finally {
      button.disabled = false;
    }
  };
})();
