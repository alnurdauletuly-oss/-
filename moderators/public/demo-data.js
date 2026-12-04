export const latestDay = 29;
export const earliestDay = -30;
export const epoch = Date.parse('2026-11-01T00:00:00+05:00');
export const dayMs = 86400000;
export const sources = {
  referral: {label:'Сарафанное радио', color:'#c4f55a'},
  instagram: {label:'Instagram', color:'#9cbafa'},
  telegram: {label:'Telegram', color:'#77d8ce'},
  direct: {label:'Прямой переход', color:'#b7a7df'}
};
export const devices = {phone:'Телефон', desktop:'Компьютер', tablet:'Планшет'};
export const issues = {
  habit: {title:'Не сохранилась отметка привычки', section:'Привычки', advice:'Проверить сохранение отметки после возвращения из фонового режима.'},
  audio: {title:'Не запустился фоновый звук', section:'Фокус', advice:'Проверить запуск аудио после нажатия на телефоне.'},
  goal: {title:'Не сохранилась новая цель', section:'Цели', advice:'Проверить сохранение при повторной отправке формы.'},
  task: {title:'Не открылась форма задачи', section:'Задачи', advice:'Проверить открытие формы после смены вкладки.'}
};
export const statuses = {new:'Новый', work:'В работе', done:'Исправлено'};
export const statusClass = {new:'new', work:'work', done:'ok'};
const actions = [
  {section:'Задачи', action:'Создал первую задачу', verb:'tasks'},
  {section:'Привычки', action:'Отметил привычку', verb:'habit'},
  {section:'Цели', action:'Создал цель', verb:'goal'},
  {section:'Фокус', action:'Завершил сессию фокуса', verb:'focus'}
];

let seed = 78293;
function roll() {
  seed = (Math.imul(seed,1664525) + 1013904223) >>> 0;
  return seed / 4294967296;
}
function sample(items) { return items[Math.floor(roll() * items.length)]; }

export const people = [];
export const sessions = [];
const volume = [21,25,27,24,31,35,29,27,25,36,32,36,30,26,31,27,34,37,43,32,31,47,51,43,46,53,47,56,51,40];
const nicknames = ['Aru','Ayan','Samal','Nova','Zere','Altai','Dana','Mira','Nuri','Nomad','Sana','Orta','Tumar','Jeli','Sunkar','Aya','Arman','Kokshe','Luna','Iris','Asel','Tarlan','Alem','Azhar'];

// Append older records so existing session and participant IDs stay stable.
const days = Array.from({length:latestDay + 1},(_,day) => day);
days.push(...Array.from({length:-earliestDay},(_,index) => earliestDay + index));
for (const day of days) {
  const dailyVolume = day < 0 ? 12 + Math.abs(day) % 9 : volume[day];
  for (let n = 0; n < dailyVolume; n++) {
    const id = 'U-' + String(people.length + 1).padStart(4,'0');
    const suffix = n < nicknames.length ? '' : '_' + (n + 1);
    const nickname = nicknames[n % nicknames.length] + suffix;
    const source = sample(['referral','referral','referral','referral','instagram','instagram','telegram','telegram','direct']);
    const device = sample(['phone','phone','phone','phone','desktop','desktop','tablet']);
    const opened = roll() < .73;
    const activated = opened && roll() < (device === 'phone' ? .49 : .62);
    const d1 = opened && roll() < (activated ? .57 : .15);
    const d7 = opened && roll() < (activated ? .33 : .09);
    const person = {id, nickname, source, device, day, opened, activated, d1, d7};
    people.push(person);
    const start = (8 * 60 + Math.floor(roll() * 13 * 60)) * 60;
    const action = sample(actions);
    const error = opened && !activated && roll() < .23 ? sample(Object.keys(issues)) : '';
    const first = [{at:0,section:'Лендинг',label:'Открыл лендинг'}];
    if (opened) {
      first.push({at:18,section:'Лендинг',label:'Нажал «Открыть JOSPAT»'},
        {at:24,section:'Сегодня',label:'Открыл JOSPAT'});
      if (error) {
        first.push({at:52,section:issues[error].section,label:'Открыл раздел'},
          {at:85,section:issues[error].section,label:issues[error].title,error});
      } else {
        first.push({at:55,section:action.section,label:'Открыл раздел'});
        if (activated) {
          if (action.verb === 'focus') first.push({at:71,section:'Фокус',label:'Запустил таймер'});
          first.push({at:action.verb === 'focus' ? 1571 : 116,section:action.section,label:action.action,primary:true});
        }
      }
    }
    function record(offset, events) {
      const id = 'S-' + String(1001 + sessions.length);
      if (events.some(event => event.primary) && (n + offset) % 3 === 0) {
        const other = actions.find(item => item.section !== action.section);
        events.push({at:events.at(-1).at + 19,section:other.section,label:'Открыл раздел'});
      }
      const appEvents = events.filter(event => event.section !== 'Лендинг');
      // Simulated active time. Long gaps, including time spent running the timer, do not all count as tab activity.
      const activeSections = {};
      let activeSeconds = 0;
      for (const [index,event] of appEvents.entries()) {
        const next = appEvents[index + 1];
        const duration = next ? Math.min(60,next.at - event.at) : 12 + n % 15;
        activeSections[event.section] = (activeSections[event.section] || 0) + duration;
        activeSeconds += duration;
      }
      sessions.push({id,person,day:day + offset,start,events,activeSeconds,activeSections,first:offset === 0});
    }
    record(0,first);
    for (const [offset, returned] of [[1,d1],[7,d7]]) {
      if (!returned || day + offset > latestDay) continue;
      record(offset,[
        {at:0,section:'Сегодня',label:'Вернулся в JOSPAT'},
        {at:21,section:action.section,label:'Открыл раздел'},
        {at:action.verb === 'focus' ? 1550 : 97,section:action.section,label:action.action.replace('первую ',''),primary:true}
      ]);
    }
  }
}

const examples = [
  [29,'Привычки','На телефоне иногда не сохраняется отметка','После отметки я свернул браузер, а когда открыл его снова, день остался пустым.','new','habit'],
  [29,'Фокус','Звук дождя не включился с первого раза','Таймер сразу запустился. Звук появился после второго нажатия.','new','audio'],
  [28,'Цели','Хочется видеть ближайший шаг сразу','Когда открываю цель, было бы удобно сразу видеть, какой шаг стоит сделать сегодня.','work'],
  [27,'Навигация','Нашла задачу, которую оставила вчера','Сегодняшний экран помог быстро вернуться к тому, на чём я остановилась.','done'],
  [26,'Задачи','Форма открылась после обновления','В календаре нажал «Новая задача», но поле появилось только после обновления страницы.','work','task'],
  [25,'Фокус','Стало удобно работать короткими сессиями','За вечер сделал две короткие сессии. Звёзды дали понять, что я действительно закончил.','new'],
  [23,'Дневник','Хотелось бы просматривать прошлую неделю','Сон и энергию отмечаю вечером. Иногда хочу сравнить сразу несколько дней.','new'],
  [21,'Цели','Создание цели прервалось','Вернулся в приложение после переключения вкладки и повторил сохранение.','done','goal'],
  [19,'Навигация','На телефоне долго искал трекер','Я открыл «Сегодня» и нашёл привычки через список разделов.','work'],
  [17,'Привычки','Нравится недельный вид','По дням сразу вижу, когда отмечал привычку.','done']
];
export const feedback = examples.map(([day,section,title,body,status,error],i) => {
  const linked = error && sessions.find(session => session.day === day && session.events.some(event => event.error === error));
  return {id:'R-' + (201 + i),day,section,title,body,status,session:linked?.id || ''};
});
