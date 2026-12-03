import {authStorageKey, signedInKey, rememberedKey, managementGet} from './session.js';

const byID = (id) => document.getElementById(id);
const login = byID('login');
const list = byID('diagnostics');
const access = byID('restore-access');
const message = byID('message');
const previous = byID('prev');
const next = byID('next');
const keyInput = byID('key');
const submitLogin = byID('login-form').querySelector('button');
const rows = byID('rows');
const knownStatus = new Map([
  ['active', '可用'], ['disabled', '已停用'], ['unavailable', '不可用'], ['unknown', '未知'],
]);
const errors = new Map([
  ['access', '管理请求被访问层拦截。请先恢复 Cloudflare Access 会话，再打开插件。'],
  ['key', 'CPA 拒绝了管理请求。请检查管理密钥和远程管理设置。'],
  ['plugin', '诊断接口不可用。请确认 CPA 构建支持动态插件并且插件已启用。'],
  ['unexpected_response', '管理接口返回了无法识别的响应。'],
  ['host_auth_list_unavailable', 'CPA 暂时无法提供认证列表。请重试刷新。'],
]);
let sessionKey = '';
let panelKey = readPanelKey();
let page = 1;
let filters = {search: '', status: ''};
let pending;

function readPanelKey() {
  try {
    return rememberedKey(window.localStorage, window.location);
  } catch {
    return '';
  }
}

function showStatus(text, error = false) {
  message.textContent = text;
  message.classList.toggle('error', error);
  message.hidden = !text;
}

function beginRequest() {
  pending?.abort();
  pending = new AbortController();
  return pending.signal;
}

function clearRows() {
  rows.replaceChildren();
  byID('empty').hidden = true;
  byID('page-summary').textContent = '';
  previous.disabled = true;
  next.disabled = true;
}

function failure(error, loginRequest) {
  const code = error.message;
  if (code === 'access' || code === 'key' || loginRequest) {
    sessionKey = '';
    list.hidden = true;
    clearRows();
    access.hidden = code !== 'access';
    login.hidden = code === 'access' || code === 'plugin';
  }
  showStatus(errors.get(code) ?? '无法完成管理请求。请检查连接后重试。', true);
}

async function connect(key) {
  const signal = beginRequest();
  sessionKey = '';
  clearRows();
  list.hidden = true;
  access.hidden = true;
  login.hidden = true;
  showStatus('正在验证管理登录…');
  try {
    const status = await managementGet('status', key, null, signal);
    if (signal.aborted) return;
    if (status?.bps_status !== 'post_selection_executor_unavailable' ||
        typeof status.version !== 'string') throw new Error('unexpected_response');
    sessionKey = key;
    page = 1;
    list.hidden = false;
    await loadPage(page);
  } catch (error) {
    if (!signal.aborted) failure(error, true);
  } finally {
    submitLogin.disabled = false;
  }
}

async function loadPage(requestedPage) {
  if (!sessionKey) return;
  const signal = beginRequest();
  const query = new URLSearchParams({page: String(requestedPage)});
  if (filters.search) query.set('q', filters.search);
  if (filters.status) query.set('status', filters.status);
  clearRows();
  list.setAttribute('aria-busy', 'true');
  showStatus('正在加载认证文件…');
  try {
    const data = await managementGet('accounts', sessionKey, query, signal);
    if (signal.aborted) return;
    if (!Array.isArray(data?.accounts) || !Number.isInteger(data.page) ||
        !Number.isInteger(data.pages) || !Number.isInteger(data.total)) {
      throw new Error('unexpected_response');
    }
    page = data.page;
    const newRows = document.createDocumentFragment();
    for (const entry of data.accounts) {
      const row = document.createElement('tr');
      row.insertCell().textContent = entry.name;
      const badge = document.createElement('span');
      badge.className = 'badge';
      badge.dataset.state = knownStatus.has(entry.status) ? entry.status : 'unknown';
      badge.textContent = knownStatus.get(entry.status) ?? '未知';
      row.insertCell().append(badge);
      newRows.append(row);
    }
    rows.replaceChildren(newRows);
    byID('empty').hidden = data.total !== 0;
    byID('page-summary').textContent = `共 ${data.total} 项 · 第 ${page} / ${data.pages} 页`;
    previous.disabled = page <= 1;
    next.disabled = page >= data.pages;
    showStatus('');
  } catch (error) {
    if (!signal.aborted) failure(error, false);
  } finally {
    if (!signal.aborted) list.removeAttribute('aria-busy');
  }
}

function signedOut() {
  pending?.abort();
  sessionKey = '';
  list.hidden = true;
  list.removeAttribute('aria-busy');
  access.hidden = true;
  clearRows();
  login.hidden = false;
  showStatus('');
}

function syncPanelAppearance() {
  const scheme = window.matchMedia('(prefers-color-scheme: dark)');
  let panelRoot;
  try {
    if (window.parent !== window &&
        window.parent.location.origin === window.location.origin &&
        window.parent.location.pathname === '/management.html') {
      panelRoot = window.parent.document.documentElement;
    }
  } catch {
    // A separate origin cannot supply a trusted theme.
  }
  const apply = () => {
    const selected = panelRoot?.dataset.theme;
    document.documentElement.dataset.theme = panelRoot ? selected ?? 'light' :
      (scheme.matches ? 'dark' : 'light');
  };
  if (panelRoot) {
    new MutationObserver(apply).observe(panelRoot, {attributes: true, attributeFilter: ['data-theme']});
    const header = panelRoot.querySelector('.main-header');
    const actions = header?.querySelector('.header-actions');
    const iframe = window.frameElement;
    if (header && iframe) {
      const updateInset = () => {
        const headerBottom = header.getBoundingClientRect().bottom;
        const actionsBottom = actions?.getBoundingClientRect().bottom ?? headerBottom;
        // The panel fills the viewport behind its floating header. The iframe
        // can move during the panel's route transition without resizing.
        const top = Math.min(0, iframe.getBoundingClientRect().top);
        const inset = Math.max(0, Math.ceil(Math.max(headerBottom, actionsBottom) - top)) + 8;
        document.documentElement.style.setProperty('--panel-inset-top', `${inset}px`);
      };
      const observer = new ResizeObserver(updateInset);
      for (const element of [header, actions, iframe]) {
        if (element) observer.observe(element);
      }
      updateInset();
    }
  } else {
    scheme.addEventListener('change', apply);
  }
  apply();
}

byID('login-form').addEventListener('submit', (event) => {
  event.preventDefault();
  const key = keyInput.value.trim();
  keyInput.value = '';
  if (!key) return;
  submitLogin.disabled = true;
  void connect(key);
});
byID('search-form').addEventListener('submit', (event) => {
  event.preventDefault();
  filters = {search: byID('search').value, status: byID('filter').value};
  void loadPage(1);
});
byID('refresh').addEventListener('click', () => void loadPage(page));
previous.addEventListener('click', () => void loadPage(page - 1));
next.addEventListener('click', () => void loadPage(page + 1));
access.addEventListener('click', () => {
  try {
    window.top.location.reload();
  } catch {
    window.location.reload();
  }
});
window.addEventListener('storage', (event) => {
  if (event.key !== authStorageKey && event.key !== signedInKey && event.key !== null) return;
  const current = readPanelKey();
  if (current === panelKey) return;
  panelKey = current;
  if (current) void connect(current);
  else signedOut();
});

syncPanelAppearance();
if (panelKey) void connect(panelKey);
else signedOut();
