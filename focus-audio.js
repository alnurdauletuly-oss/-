const focusSounds = [
  {id:'rain', title:'Дождь', scene:'Капли за окном', file:'focus-rain.mp3', author:'Snoopy20111', source:'Snoopy20111/sounds/399072'},
  {id:'relax', title:'Релаксация', scene:'Спокойный эмбиент', author:'freelncr', source:'freelncr/sounds/553417'},
  {id:'space-1', title:'Интерстеллар', scene:'Cornfield Chase · Ханс Циммер', video:'JuSsvM8B4Jc', spotify:'6pWgRkpqVfxnj3WuIcJ7WP'},
  {id:'birds', title:'Птицы', scene:'Утренний хор', author:'Simon Spiers', source:'Simon%20Spiers/sounds/516876'},
  {id:'waves', title:'Волны', scene:'Океанский берег', author:'SamsterBirdies', source:'SamsterBirdies/sounds/578524'},
  {id:'wind', title:'Ветер', scene:'Ветер в кронах деревьев', author:'willstepp', source:'willstepp/sounds/188288'},
  {id:'thunder', title:'Гроза', scene:'Дождь и раскаты грома', author:'Arctura', source:'Arctura/sounds/39828', license:'by/3.0'},
  {id:'crickets', title:'Сверчки', scene:'Ночной луг', author:'Nox_Sound', source:'Nox_Sound/sounds/637083'}
];
const legacyFocusSounds = {quiet:'relax', noise:'relax', space:'space-1', ambient:'space-1', 'space-2':'space-1'};
const focusFadeDuration = 2000;
const focusTrack = new Audio();
focusTrack.loop = true;
focusTrack.preload = 'none';
let loadedFocusSound = '';
let focusPlayback = 'paused';
let focusPlaybackRevision = 0;
let focusAudioContext, focusAudioGain;
let focusFadeTimer = null;
let focusVolumeTarget = 100;
let focusVideoPlayer, focusVideoHost, focusVideoScript, focusVideoReady;

function findFocusSound(id) {
  return focusSounds.find(sound => sound.id === id);
}

function normalizeFocusSound(id) {
  if (Object.hasOwn(legacyFocusSounds,id)) return legacyFocusSounds[id];
  return findFocusSound(id)?.id || 'rain';
}

function validFocusSound(id) {
  return typeof id === 'string' && (Boolean(findFocusSound(id)) || Object.hasOwn(legacyFocusSounds,id));
}

function focusArt(sound) {
  return `audio/art/${sound.id}.webp`;
}

function focusAmbienceScreen() {
  return `<section class="panel ambience-panel" aria-labelledby="ambience-title">
    <h2 id="ambience-title">Фоновые звуки</h2>
    <div class="ambience-scene">
      <img id="ambience-art" alt="" width="3840" height="2160" loading="lazy" decoding="async" sizes="(max-width: 1100px) 92vw, 1024px">
      <div class="ambience-now">
        <p id="ambience-track-title"></p>
        <p id="ambience-track-scene"></p>
        <button type="button" class="primary" id="ambience-play"></button>
        <p id="ambience-status" role="status"></p>
      </div>
    </div>
    <div id="ambience-video" hidden></div>
    <div class="ambience-library" role="group" aria-label="Выбор фонового звука">
      ${focusSounds.map(sound=>`<button class="ambience-choice" type="button" data-focus-sound="${sound.id}">
        <img src="${focusArt(sound)}" alt="" width="418" height="418" loading="lazy">
        <span>${sound.title}</span>
      </button>`).join('')}
    </div>
    <div class="ambience-tools">
      <p><a id="ambience-credit" target="_blank" rel="noopener"></a><span id="ambience-license-label"> · <a id="ambience-license" target="_blank" rel="noopener"></a></span></p>
      <label class="ambience-volume" id="ambience-volume">Громкость<input id="focus-volume" type="range" min="0" max="100"></label>
    </div>
  </section>`;
}

function updateFocusAmbience() {
  const scene = $('ambience-art');
  if (focusVideoHost && !focusVideoHost.isConnected) pauseFocusAmbience();
  if (!scene) return;
  const options = focusOptions();
  const sound = findFocusSound(options.sound);
  if (scene.dataset.sound !== sound.id) {
    scene.dataset.sound = sound.id;
    const scenePath = `audio/scenes/${sound.id}`;
    scene.srcset = `${scenePath}-1280.webp 1280w, ${scenePath}-3840.webp 3840w`;
    scene.src = `${scenePath}-1280.webp`;
  }
  $('ambience-track-title').textContent = sound.title;
  $('ambience-track-scene').textContent = sound.scene;
  const busy = focusPlayback === 'loading';
  const external = focusPlayback === 'external';
  $('ambience-play').textContent = busy ? 'Отменить загрузку' : focusPlayback === 'playing' ? 'Пауза' : sound.video ? 'Открыть плеер' : 'Включить звук';
  $('ambience-status').textContent = busy ? 'Загружаем звук…' : external ? 'Трек в плеере Spotify.' : focusPlayback === 'error' ? 'Не удалось включить звук. Попробуй ещё раз.' : '';
  const credit = $('ambience-credit');
  const license = $('ambience-license');
  $('ambience-license-label').hidden = Boolean(sound.video);
  credit.href = external ? `https://open.spotify.com/track/${sound.spotify}` : sound.video ? `https://www.youtube.com/watch?v=${sound.video}` : `https://freesound.org/people/${sound.source}/`;
  credit.textContent = external ? 'Ханс Циммер · Spotify' : sound.video ? 'WaterTower Music · YouTube' : `${sound.author} · Freesound`;
  license.href = `https://creativecommons.org/${sound.license ? 'licenses/' + sound.license : 'publicdomain/zero/1.0'}/`;
  license.textContent = sound.license ? 'CC BY ' + sound.license.split('/')[1] : 'CC0';
  $('focus-volume').value = options.volume;
  $('ambience-volume').hidden = external;
  for (const button of $('view').querySelectorAll('[data-focus-sound]')) {
    button.setAttribute('aria-pressed',button.dataset.focusSound === sound.id);
  }
}

function setNativeFocusVolume(value, gesture = false) {
  const volume = value / 100;
  if (!focusAudioGain) focusTrack.volume = volume;
  if (gesture && focusTrack.volume !== volume && !focusAudioGain) {
    try {
      const AudioContext = window.AudioContext || window.webkitAudioContext;
      focusAudioContext = new AudioContext();
      focusAudioGain = focusAudioContext.createGain();
      focusAudioContext.createMediaElementSource(focusTrack).connect(focusAudioGain).connect(focusAudioContext.destination);
    } catch {
      focusAudioGain = null;
    }
  }
  if (focusAudioGain) {
    focusAudioGain.gain.value = volume;
    if (gesture) void focusAudioContext.resume().catch(()=>{});
  }
}

function applyFocusVolume(value, gesture = false) {
  focusVolumeTarget = value;
  if (focusFadeTimer !== null || focusPlayback === 'loading') return;
  if (focusVideoReady) {
    if (focusPlayback === 'playing') focusVideoPlayer.setVolume(value);
  } else {
    setNativeFocusVolume(value, gesture);
  }
}

function stopFocusFade() {
  clearInterval(focusFadeTimer);
  focusFadeTimer = null;
}

function startFocusFade(setVolume) {
  stopFocusFade();
  setVolume(0);
  const start = performance.now();
  focusFadeTimer = setInterval(() => {
    const progress = Math.min(1, (performance.now() - start) / focusFadeDuration);
    setVolume(Math.round(focusVolumeTarget * progress));
    if (progress === 1) stopFocusFade();
  }, 40);
}

function loadFocusVideoAPI() {
  if (window.YT?.Player) return Promise.resolve(window.YT);
  if (focusVideoScript) return focusVideoScript;
  focusVideoScript = new Promise((resolve, reject) => {
    const script = document.createElement('script');
    const finish = (error) => {
      clearTimeout(timeout);
      delete window.onYouTubeIframeAPIReady;
      if (error) {
        script.remove();
        focusVideoScript = null;
        reject(error);
      } else {
        resolve(window.YT);
      }
    };
    const timeout = setTimeout(() => finish(new Error('YouTube API timeout')), 10000);
    window.onYouTubeIframeAPIReady = () => finish();
    script.src = 'https://www.youtube.com/iframe_api';
    script.onerror = () => finish(new Error('YouTube API unavailable'));
    document.head.append(script);
  });
  return focusVideoScript;
}

function closeFocusVideo() {
  const host = focusVideoHost;
  focusVideoHost = null;
  focusVideoReady = false;
  focusVideoPlayer?.destroy();
  focusVideoPlayer = null;
  if (host) {
    host.replaceChildren();
    host.hidden = true;
  }
}

function openFocusSpotify(sound) {
  const host = $('ambience-video');
  focusPlaybackRevision++;
  stopFocusFade();
  closeFocusVideo();
  if (!host) return;
  focusVideoHost = host;
  const player = document.createElement('iframe');
  player.className = 'ambience-spotify';
  player.title = 'Spotify — Cornfield Chase';
  player.src = `https://open.spotify.com/embed/track/${sound.spotify}`;
  player.allow = 'encrypted-media';
  host.replaceChildren(player);
  host.hidden = false;
  focusPlayback = 'external';
  updateFocusAmbience();
  host.scrollIntoView({block:'nearest'});
}

async function openFocusVideo(sound, revision) {
  const host = $('ambience-video');
  focusVideoHost = host;
  const YT = await loadFocusVideoAPI();
  if (revision !== focusPlaybackRevision || !host.isConnected) return;
  const target = document.createElement('div');
  host.replaceChildren(target);
  host.hidden = false;
  host.scrollIntoView({block:'nearest'});
  focusVideoPlayer = new YT.Player(target, {
    videoId: sound.video,
    playerVars: {playsinline:1, origin:location.origin, loop:1, playlist:sound.video},
    events: {
      onReady({target:player}) {
        if (revision !== focusPlaybackRevision) return;
        player.setVolume(0);
        focusVideoReady = true;
        focusPlayback = 'paused';
        updateFocusAmbience();
      },
      onStateChange({data, target:player}) {
        if (revision !== focusPlaybackRevision) return;
        if (data === YT.PlayerState.PLAYING && focusPlayback !== 'playing') {
          focusPlayback = 'playing';
          startFocusFade(value => player.setVolume(value));
        } else if (data === YT.PlayerState.PAUSED || data === YT.PlayerState.ENDED) {
          focusPlayback = 'paused';
          stopFocusFade();
          player.setVolume(0);
        }
        updateFocusAmbience();
      },
      onError() {
        if (revision !== focusPlaybackRevision) return;
        openFocusSpotify(sound);
      },
    },
  });
}

function pauseFocusAmbience() {
  focusPlaybackRevision++;
  stopFocusFade();
  closeFocusVideo();
  focusTrack.pause();
  focusPlayback = 'paused';
  updateFocusAmbience();
}

async function toggleFocusAmbience(id) {
  const sound = findFocusSound(id);
  if (!sound) return;
  if (sound.video && (focusPlayback === 'external' || (focusVideoReady && focusPlayback === 'paused'))) {
    focusVideoHost.scrollIntoView({block:'nearest'});
    return;
  }
  if (loadedFocusSound === id && (focusPlayback === 'playing' || focusPlayback === 'loading')) {
    pauseFocusAmbience();
    return;
  }
  const revision = ++focusPlaybackRevision;
  stopFocusFade();
  closeFocusVideo();
  const reload = loadedFocusSound !== id || focusPlayback === 'error';
  loadedFocusSound = id;
  focusVolumeTarget = focusOptions().volume;
  focusPlayback = 'loading';
  updateFocusAmbience();
  if (sound.video) {
    focusTrack.pause();
    focusTrack.removeAttribute('src');
    try {
      await openFocusVideo(sound, revision);
    } catch {
      if (revision !== focusPlaybackRevision) return;
      openFocusSpotify(sound);
    }
    return;
  }
  if (reload) {
    focusTrack.src = `audio/${sound.file || id + '.mp3'}`;
  }
  setNativeFocusVolume(0,true);
  try {
    await focusTrack.play();
    if (revision !== focusPlaybackRevision) return;
    focusPlayback = 'playing';
    startFocusFade(setNativeFocusVolume);
  } catch {
    if (revision !== focusPlaybackRevision) return;
    focusPlayback = 'error';
  }
  updateFocusAmbience();
}

function saveFocusAmbience(change) {
  const options = {...focusOptions(),...change};
  if (!save({...state,focusOptions:options})) return false;
  state.focusOptions = options;
  return true;
}

function syncFocusAmbienceSettings() {
  const {sound,volume} = focusOptions();
  if (loadedFocusSound && loadedFocusSound !== sound) pauseFocusAmbience();
  applyFocusVolume(volume);
  updateFocusAmbience();
}

function startFocusAmbience() {
  const view = $('view');
  view.addEventListener('click',event=>{
    const choice = event.target.closest('[data-focus-sound]');
    if (choice) {
      const id = choice.dataset.focusSound;
      if (!saveFocusAmbience({sound:id})) return;
      void toggleFocusAmbience(id);
      const scene = $('ambience-art').parentElement;
      if (event.detail && scene.getBoundingClientRect().bottom < 64) scene.scrollIntoView({block:'nearest'});
    } else if (event.target.closest('#ambience-play')) {
      void toggleFocusAmbience(focusOptions().sound);
    }
  });
  view.addEventListener('input',event=>{
    if (event.target.id === 'focus-volume') applyFocusVolume(event.target.valueAsNumber,true);
  });
  view.addEventListener('change',event=>{
    if (event.target.id !== 'focus-volume') return;
    if (!saveFocusAmbience({volume:event.target.valueAsNumber})) syncFocusAmbienceSettings();
  });
  focusTrack.addEventListener('pause',()=>{
    if (!focusVideoHost && !findFocusSound(loadedFocusSound)?.video && focusTrack.paused && focusPlayback === 'playing') {
      stopFocusFade();
      focusPlayback = 'paused';
      updateFocusAmbience();
    }
  });
  focusTrack.addEventListener('error',()=>{
    if (!focusTrack.error || focusPlayback !== 'playing' || findFocusSound(loadedFocusSound)?.video) return;
    stopFocusFade();
    focusPlayback = 'error';
    updateFocusAmbience();
  });
}
