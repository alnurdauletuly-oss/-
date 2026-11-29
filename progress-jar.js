const jarStarPositions = [
  [0,251],[-38,253],[38,250],[-76,247],[76,246],
  [-19,221],[19,221],[-57,218],[57,216],
  [-2,191],[-39,190],[38,188],[-77,185],[77,188],
  [-19,160],[19,159],[-57,158],[57,156],[-94,154],[94,153],
  [0,129],[-39,129],[39,127],[-77,125]
];
let selectedStarId = '';
let progressJarPage = 0;
let pendingProgressStar = '';
let progressStarObserver;

function queueProgressStar(id) {
  const index = progressStars().findIndex(star => star.id === id);
  if (index < 0) return;
  pendingProgressStar = selectedStarId = id;
  progressJarPage = Math.floor(index / jarStarPositions.length);
}

function observeProgressStar() {
  progressStarObserver?.disconnect();
  const jar = $('progress-jar');
  const star = jar?.querySelector('.awaiting-reveal');
  if (!star) return;

  const reveal = () => {
    if (pendingProgressStar !== star.dataset.progressStar) return;
    pendingProgressStar = '';
    star.classList.replace('awaiting-reveal','just-earned');
  };
  if (matchMedia('(prefers-reduced-motion: reduce)').matches || !('IntersectionObserver' in window)) {
    reveal();
    return;
  }
  progressStarObserver = new IntersectionObserver(([entry],observer) => {
    if (entry.intersectionRatio < .65 || !star.isConnected) return;
    observer.disconnect();
    reveal();
  },{threshold:.65});
  progressStarObserver.observe(jar.querySelector('.jar-stage'));
}

function updateProgressJar() {
  const section = $('progress-jar');
  if (!section) return;
  section.outerHTML = progressJarScreen();
  observeProgressStar();
}

function progressStars() {
  const sessions = (state.focusSessions || []).map(session=>({
    id:`focus-${session.id}`, day:key(new Date(session.date)), date:session.date,
    name:session.taskName || 'Самостоятельная сессия', detail:`Фокус · ${session.minutes} мин`, kind:'focus'
  }));
  const stages = goalSteps().filter(({goal,step}) => goalMode(goal) === 'stages' && milestone(step) && step.done && step.doneAt)
    .map(({goal,step})=>({
      id:`stage-${goal.id}-${step.id}`, day:step.doneAt, date:step.doneAt,
      name:step.text, detail:`Этап цели · ${goal.title}`, kind:'stage'
    }));
  return [...sessions,...stages].sort((a,b)=>b.day.localeCompare(a.day) || b.date.localeCompare(a.date));
}

function progressStarDetail(star) {
  return star ? `<div><strong>${safe(star.name)}</strong><p>${safe(star.detail)}</p></div>
    <time datetime="${safe(star.day)}">${showGoalDate(star.day)}</time>` :
    '<p>Первая звезда появится после завершённой фокус-сессии или выполненного этапа цели.</p>';
}

function progressJarScreen() {
  const stars = progressStars();
  const pageSize = jarStarPositions.length;
  const lastPage = Math.max(0,Math.ceil(stars.length / pageSize) - 1);
  progressJarPage = Math.min(progressJarPage,lastPage);
  const start = progressJarPage * pageSize;
  const visible = stars.slice(start,start + pageSize);
  const selected = visible.find(star=>star.id === selectedStarId) || visible[0];
  const plot = visible.map((star,index) => {
    const slot = visible.length - index - 1;
    const [x,y] = jarStarPositions[slot];
    const tilt = (slot * 17) % 41 - 20;
    const effect = star.id === pendingProgressStar ? ' awaiting-reveal' : '';
    return `<button type="button" class="jar-star ${star.kind} shade-${slot % 3}${effect}" style="--star-x:${x}px;--star-y:${y}px;--star-angle:${tilt}deg"
      data-progress-star="${safe(star.id)}" aria-pressed="${star === selected}" aria-label="${safe(star.name + ' · ' + star.detail)}">
      <span class="jar-star-flight" aria-hidden="true"><i></i></span></button>`;
  }).join('');
  return `<section class="panel progress-jar" id="progress-jar" tabindex="-1" aria-labelledby="progress-jar-title">
    <div class="jar-head"><h2 id="progress-jar-title">Капсула прогресса</h2><p>Всего звёзд <strong>${stars.length}</strong></p></div>
    <div class="jar-stage" ${visible.length ? 'role="group" aria-label="Собранные звёзды"' : 'aria-hidden="true"'}>
      <div class="jar-glass" aria-hidden="true"></div>
      <div class="jar-neck" aria-hidden="true"></div>
      <div class="jar-rim" aria-hidden="true"></div>
      ${plot}
    </div>
    <div class="jar-details">
      <div class="jar-detail" aria-live="polite">${progressStarDetail(selected)}</div>
      ${lastPage ? `<div class="jar-pages">
        <button type="button" data-star-page="-1" ${progressJarPage === 0 ? 'disabled' : ''}>Новее</button>
        <span>${progressJarPage + 1} / ${lastPage + 1}</span>
        <button type="button" data-star-page="1" ${progressJarPage === lastPage ? 'disabled' : ''}>Раньше</button>
      </div>` : ''}
    </div>
  </section>`;
}

function selectProgressStar(button) {
  const star = progressStars().find(item => item.id === button.dataset.progressStar);
  if (!star) return;
  selectedStarId = star.id;
  const jar = $('progress-jar');
  jar.querySelector('[aria-pressed="true"]')?.setAttribute('aria-pressed','false');
  button.setAttribute('aria-pressed','true');
  jar.querySelector('.jar-detail').innerHTML = progressStarDetail(star);
}

function changeProgressJarPage(direction) {
  progressJarPage = Math.max(0,progressJarPage + Number(direction));
  selectedStarId = '';
  updateProgressJar();
  const section = $('progress-jar');
  (section.querySelector(`[data-star-page="${direction}"]:not(:disabled)`) ||
    section.querySelector('[data-progress-star]'))?.focus({preventScroll:true});
}
