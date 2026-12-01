/* 前端逻辑：纯原生实现，无构建步骤，改完刷新即可。 */

const state = {
  config: null,
  loading: false,
};

const el = {
  input: document.getElementById('link-input'),
  clearBtn: document.getElementById('clear-btn'),
  pasteBtn: document.getElementById('paste-btn'),
  parseBtn: document.getElementById('parse-btn'),
  parseLabel: document.querySelector('#parse-btn .btn-label'),
  spinner: document.querySelector('#parse-btn .spinner'),
  chips: document.getElementById('platform-chips'),
  status: document.getElementById('status'),
  result: document.getElementById('result'),
  cover: document.getElementById('cover-img'),
  kindBadge: document.getElementById('kind-badge'),
  platformBadge: document.getElementById('platform-badge'),
  durationBadge: document.getElementById('duration-badge'),
  title: document.getElementById('result-title'),
  avatar: document.getElementById('author-avatar'),
  author: document.getElementById('author-name'),
  desc: document.getElementById('result-desc'),
  facts: document.getElementById('extra-facts'),
  warning: document.getElementById('warning-box'),
  linksTitle: document.getElementById('links-title'),
  linksCount: document.getElementById('links-count'),
  linksList: document.getElementById('links-list'),
  imagesGrid: document.getElementById('images-grid'),
  playerCard: document.getElementById('player-card'),
  player: document.getElementById('player'),
  playerQuality: document.getElementById('player-quality'),
  playerDownload: document.getElementById('player-download'),
  playerClose: document.getElementById('player-close'),
  playerAutoplay: document.getElementById('player-autoplay'),
  playerError: document.getElementById('player-error'),
  limits: document.getElementById('limits-text'),
  toast: document.getElementById('toast'),
};

const KIND_TEXT = { video: '视频', images: '图集', title: '仅标题' };

init();

async function init() {
  restoreAutoplay();
  bindEvents();
  await loadConfig();
  // 支持 ?url= 直接解析，便于把解析结果做成可分享的链接。
  const preset = new URLSearchParams(location.search).get('url');
  if (preset) {
    el.input.value = preset;
    el.clearBtn.hidden = false;
    parse();
  }
}

function bindEvents() {
  el.parseBtn.addEventListener('click', () => parse());
  el.pasteBtn.addEventListener('click', pasteFromClipboard);
  el.clearBtn.addEventListener('click', () => {
    el.input.value = '';
    el.clearBtn.hidden = true;
    el.input.focus();
  });
  el.input.addEventListener('input', () => {
    el.clearBtn.hidden = !el.input.value.trim();
  });
  el.input.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      parse();
    }
  });
  el.playerClose.addEventListener('click', closePlayer);
  el.player.addEventListener('error', onPlayerError);
  el.playerAutoplay.addEventListener('change', () => {
    saveAutoplay(el.playerAutoplay.checked);
    toast(el.playerAutoplay.checked ? '已开启自动播放' : '已关闭自动播放');
  });
}

const AUTOPLAY_KEY = 'vp.autoplay';
function restoreAutoplay() {
  try {
    el.playerAutoplay.checked = localStorage.getItem(AUTOPLAY_KEY) === '1';
  } catch (error) {
    // 隐私模式下 localStorage 可能不可用，保持默认关闭。
  }
}
function saveAutoplay(on) {
  try {
    localStorage.setItem(AUTOPLAY_KEY, on ? '1' : '0');
  } catch (error) {
    // 存储失败不影响本次会话的开关状态。
  }
}

async function loadConfig() {
  try {
    const response = await fetch('/api/config');
    const payload = await response.json();
    state.config = payload.data;
    renderChips();
    renderLimits();
  } catch (error) {
    showStatus('error', '读取服务配置失败', '请确认后端已启动');
  }
}

function renderChips() {
  const platforms = state.config?.platforms || [];
  el.chips.innerHTML = platforms
    .map((item) => {
      const classes = ['chip'];
      if (!item.enabled) classes.push('warn');
      if (item.needs_proxy && !state.config.proxy_configured) classes.push('warn');
      const suffix = !item.enabled
        ? '（未启用）'
        : item.needs_proxy && !state.config.proxy_configured
        ? '（需代理）'
        : '';
      return `<span class="${classes.join(' ')}">${escapeHtml(item.name)}${suffix}</span>`;
    })
    .join('');
}

function renderLimits() {
  const limits = state.config?.limits || {};
  const parts = [];
  if (limits.max_size_mb) parts.push(`单文件上限 ${limits.max_size_mb}MB`);
  if (limits.max_duration_text) parts.push(`时长上限 ${limits.max_duration_text}`);
  if (limits.max_images) parts.push(`图集最多 ${limits.max_images} 张`);
  el.limits.textContent = parts.join(' · ');
}

async function pasteFromClipboard() {
  try {
    const text = await navigator.clipboard.readText();
    if (!text) {
      toast('剪贴板是空的');
      return;
    }
    el.input.value = text.trim();
    el.clearBtn.hidden = false;
    parse();
  } catch (error) {
    toast('浏览器不允许读取剪贴板，请手动粘贴');
  }
}

function setLoading(loading) {
  state.loading = loading;
  el.parseBtn.disabled = loading;
  el.spinner.hidden = !loading;
  el.parseLabel.textContent = loading ? '解析中…' : '开始解析';
}

async function parse() {
  const text = el.input.value.trim();
  if (!text) {
    showStatus('info', '先粘贴一个链接', '支持整段分享文案，会自动提取其中的链接');
    return;
  }
  if (state.loading) return;
  setLoading(true);
  el.result.hidden = true;
  closePlayer();
  hideStatus();
  try {
    const response = await fetch('/api/parse', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ text }),
    });
    const payload = await response.json();
    if (!payload.success) {
      showStatus('error', payload.message || '解析失败', payload.hint || '');
      return;
    }
    renderResult(payload.data);
  } catch (error) {
    showStatus('error', '网络请求失败', '检查服务是否在运行，或稍后重试');
  } finally {
    setLoading(false);
  }
}

function renderResult(data) {
  hideStatus();
  el.result.hidden = false;
  state.lastTitle = data.title || '';

  el.cover.src = data.cover || '';
  if (!data.cover) el.cover.style.display = 'none';
  el.cover.onload = () => {
    el.cover.style.display = 'block';
  };
  el.cover.onerror = () => {
    // 封面挂了就退回底色渐变，别留一个破图图标。
    el.cover.style.display = 'none';
  };
  el.kindBadge.textContent = KIND_TEXT[data.kind] || '内容';
  el.kindBadge.hidden = !data.kind;
  el.platformBadge.textContent = data.platform_name || data.platform;
  el.durationBadge.textContent = data.duration_text || '';
  el.durationBadge.hidden = !data.duration_text;
  el.title.textContent = data.title || '（无标题）';

  if (data.avatar) {
    el.avatar.src = data.avatar;
    el.avatar.hidden = false;
    el.avatar.onerror = () => {
      el.avatar.hidden = true;
    };
  } else {
    el.avatar.hidden = true;
  }
  el.author.textContent = data.author ? `@${data.author}` : '';
  el.author.hidden = !data.author;

  el.desc.textContent = data.description || '';
  el.desc.hidden = !data.description;

  el.facts.innerHTML = Object.entries(data.extra || {})
    .filter(([, value]) => value)
    .map(([label, value]) => `<span class="fact">${escapeHtml(label)} ${escapeHtml(String(value))}</span>`)
    .join('');

  if (data.warning) {
    el.warning.hidden = false;
    el.warning.textContent = data.warning;
  } else {
    el.warning.hidden = true;
  }

  const items = data.items || [];
  const videos = items.filter((item) => item.kind === 'video');
  const images = items.filter((item) => item.kind === 'image');

  el.linksTitle.textContent = videos.length ? '下载地址' : '可用内容';
  el.linksCount.textContent = items.length ? `${items.length} 个` : '';
  renderLinks(videos);
  renderImages(images, data.title);
  // 解析完成即展示播放器（首个视频），但不自动播放，由用户点原生控件开始。
  if (videos.length) {
    const first = videos[0];
    openPlayer(first, withFilename(first.download_url, first));
  }
  el.result.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
}

function renderLinks(items) {
  el.linksList.innerHTML = '';
  if (!items.length) {
    const li = document.createElement('li');
    li.className = 'link-item';
    li.innerHTML = '<div class="link-main"><div class="link-title">没有可下载的媒体地址</div><div class="link-sub">看上方提示了解原因</div></div>';
    el.linksList.appendChild(li);
    return;
  }
  items.forEach((item) => {
    const li = document.createElement('li');
    li.className = 'link-item';
    const sub = [item.ext ? item.ext.toUpperCase() : '', item.size_text, item.note]
      .filter(Boolean)
      .join(' · ');
    const downloadUrl = withFilename(item.download_url, item);
    li.innerHTML = `
      <span class="quality">${escapeHtml(item.quality || '原画')}</span>
      <div class="link-main">
        <div class="link-title">${escapeHtml(item.kind === 'video' ? '视频源文件' : '媒体文件')}</div>
        <div class="link-sub">${escapeHtml(sub || '未知大小')}</div>
      </div>
      <div class="link-actions">
        <button class="mini ghost" type="button" data-copy="${escapeAttr(item.url)}">复制直链</button>
        <a class="mini primary" href="${escapeAttr(downloadUrl)}" download>下载</a>
      </div>`;
    li.querySelector('[data-copy]').addEventListener('click', (event) => {
      copyText(event.currentTarget.dataset.copy);
    });
    el.linksList.appendChild(li);
  });
}

function openPlayer(item, downloadUrl) {
  // 播放走同一个签名代理，只是把响应头改成 inline；不暴露 CDN 直链。
  // 是否自动开始由播放器标题栏的开关决定（默认关，状态本地记忆）。
  const playUrl = `${downloadUrl}&inline=true`;
  el.playerQuality.textContent = item.quality ? `· ${item.quality}` : '';
  el.playerDownload.href = downloadUrl;
  el.playerError.hidden = true;
  el.playerCard.hidden = false;
  el.player.poster = el.cover.src || '';
  el.player.src = playUrl;
  el.player.load();
  if (el.playerAutoplay.checked) startAutoplay();
}

function startAutoplay() {
  // 浏览器通常禁止「有声」自动播放：先尝试有声，被拦截则静音重播。
  el.player.muted = false;
  const attempt = el.player.play();
  if (!attempt || typeof attempt.catch !== 'function') return;
  attempt.catch(() => {
    el.player.muted = true;
    el.player.play().catch(() => {
      // 静音仍被拦截时保持暂停，用户点原生控件即可。
    });
    toast('浏览器限制有声自动播放，已静音；点播放器可开启声音');
  });
}

function closePlayer() {
  if (!el.player) return;
  el.player.pause();
  el.player.muted = false;
  el.player.removeAttribute('src');
  el.player.load();
  el.playerCard.hidden = true;
  el.playerError.hidden = true;
}

function onPlayerError() {
  const mediaError = el.player.error;
  if (!mediaError) return;
  const messages = {
    1: '播放被中止',
    2: '网络错误，检查服务是否可访问',
    3: '视频解码失败，该格式浏览器可能不支持',
    4: '源地址不可用或已过期，请重新解析后再播放',
  };
  el.playerError.textContent = messages[mediaError.code] || '播放失败，可尝试下载后用本地播放器打开';
  el.playerError.hidden = false;
}

function renderImages(images, title) {
  if (!images.length) {
    el.imagesGrid.hidden = true;
    el.imagesGrid.innerHTML = '';
    return;
  }
  el.imagesGrid.hidden = false;
  el.imagesGrid.innerHTML = images
    .map((item, index) => {
      const url = withFilename(item.download_url, item, `-${index + 1}`);
      // 图片直链(如 p9-sign.douyinpic.com)带防盗链，浏览器直接加载会 403；
      // 缩略图改走本站签名代理(inline=true)，由后端补 Referer/Cookie。
      const thumb = item.download_url ? `${url}&inline=true` : item.url;
      return `<a href="${escapeAttr(url)}" download title="下载第 ${index + 1} 张">
        <img src="${escapeAttr(thumb)}" alt="" loading="lazy" />
        <span>${index + 1}</span>
      </a>`;
    })
    .join('');
}

function withFilename(base, item, suffix = '') {
  if (!base) return '';
  const params = new URLSearchParams();
  params.set('name', buildFilename(state.lastTitle || '', item, suffix));
  params.set('quality', item.quality || '');
  return `${base}&${params.toString()}`;
}

function buildFilename(title, item, suffix) {
  const clean = (title || '').replace(/[\\/:*?"<>|\r\n\t]/g, ' ').trim().slice(0, 60);
  const quality = item.quality ? `_${item.quality}` : '';
  const ext = item.ext || (item.kind === 'image' ? 'jpg' : 'mp4');
  return `${clean || 'video'}${quality}${suffix}.${ext}`;
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast('直链已复制');
  } catch (error) {
    toast('复制失败，请手动选择地址');
  }
}

function showStatus(kind, title, hint) {
  el.status.hidden = false;
  el.status.className = `panel status-panel ${kind === 'error' ? 'error' : 'info'}`;
  el.status.innerHTML = `
    <div class="status-title">${kind === 'error' ? '⚠️' : 'ℹ️'} ${escapeHtml(title)}</div>
    ${hint ? `<div class="status-hint">${escapeHtml(hint)}</div>` : ''}`;
}

function hideStatus() {
  el.status.hidden = true;
  el.status.innerHTML = '';
}

let toastTimer = null;
function toast(message) {
  el.toast.textContent = message;
  el.toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => {
    el.toast.hidden = true;
  }, 1800);
}

function escapeHtml(value) {
  return String(value ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;');
}

function escapeAttr(value) {
  return escapeHtml(value).replace(/'/g, '&#39;');
}
