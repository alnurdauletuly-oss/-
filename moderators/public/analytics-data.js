export const dayMs = 86400000;
export const epoch = -5 * 60 * 60 * 1000;
export const sources = {
  referral: {label:'Сарафанное радио', color:'#c4f55a'},
  instagram: {label:'Instagram', color:'#9cbafa'},
  telegram: {label:'Telegram', color:'#77d8ce'},
  direct: {label:'Прямой переход', color:'#b7a7df'},
  tiktok: {label:'TikTok', color:'#f1b6bb'},
  other: {label:'Другой источник', color:'#a8b5af'}
};
export const devices = {phone:'Телефон', desktop:'Компьютер', tablet:'Планшет'};
export const issues = {
  runtime_error: {title:'Ошибка интерфейса', section:'Разные разделы', advice:'Проверь раздел и время в связанных сессиях.'},
  save_error: {title:'Ошибка сохранения', section:'Разные разделы', advice:'Сопоставь время ошибки с журналом Go-сервера.'}
};
export const statuses = {new:'Новый', work:'В работе', done:'Исправлено'};
export const statusClass = {new:'new', work:'work', done:'ok'};

export async function loadAnalytics() {
  const response = await fetch('/api/moderator/analytics', {cache:'no-store', signal:AbortSignal.timeout(10000)});
  if (!response.ok) throw new Error('Analytics unavailable');
  const report = await response.json();
  if (report.epoch !== epoch || !Number.isInteger(report.earliestDay) || !Number.isInteger(report.latestDay) ||
      report.earliestDay > report.latestDay || !Array.isArray(report.people) || !Array.isArray(report.sessions)) {
    throw new Error('Invalid analytics report');
  }
  const people = new Map(report.people.map(person => [person.id, person]));
  const sessions = report.sessions.map(session => ({...session, person:people.get(session.personId)}));
  if (sessions.some(session => !session.person)) throw new Error('Missing analytics participant');
  return {...report, sessions};
}
