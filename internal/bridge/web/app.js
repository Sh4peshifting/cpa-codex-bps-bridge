import {authStorageKey, signedInKey, rememberedKey, managementGet, managementPost} from './session.js';
import {firstSetup} from './setup.js';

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
  ['codex_identity_unavailable', '当前 Codex 文件缺少可验证的账号、用户或工作区身份。'],
  ['bps_credential_verification_failed', 'BPS 凭据验证失败。请确认授权账号、用户与工作区一致。'],
  ['bps_credential_identity_mismatch', '授权账号、用户或工作区与选定的 Codex 文件不匹配。请重新授权。'],
  ['bps_credential_expired', '服务方返回的 BPS 凭据已过期。请重新授权。'],
  ['bps_credential_verifier_unavailable', 'BPS 签名密钥或验证服务暂不可用。请检查设置后重新授权。'],
  ['bps_oauth_not_configured', '请先配置已获许可的 BPS OAuth 端点。'],
  ['bps_forwarding_not_configured', '请先保存专用 Key、获准模型和 BPS 转发地址。'],
  ['bps_upstream_changed', 'BPS 转发地址已变更。请确认新地址并重新授权。'],
  ['bps_reauthorization_required', '请重新授权此 BPS 账号。'],
  ['bps_device_authorization_denied', '服务方拒绝了这次设备授权。'],
  ['bps_device_session_expired', '设备码已过期，请重新开始授权。'],
  ['bps_device_authorization_failed', '无法从服务方取得设备码。'],
  ['bps_device_authorization_disabled', '服务方未开启设备码登录。请检查账号的安全设置后重试。'],
  ['bps_device_rate_limited', '服务方暂时限制申请设备码。请稍后重试。'],
  ['bps_browser_oauth_not_configured', '请先配置服务方注册的浏览器授权端点和 CPA 同源回调。'],
  ['bps_browser_session_expired', '浏览器授权已过期，请重新开始。'],
  ['bps_browser_authorization_denied', '服务方拒绝了这次浏览器授权。'],
  ['bps_browser_code_invalid', '浏览器返回的授权码无效。'],
  ['bps_authorization_configuration_changed', '授权期间配置发生变化，请重新开始。'],
  ['bps_token_request_failed', '无法从服务方取得 BPS 凭据。'],
  ['bps_credential_save_failed', 'CPA 无法保存 BPS 凭据。'],
]);
let sessionKey = '';
let panelKey = readPanelKey();
let page = 1;
let filters = {search: '', status: ''};
let pending;
let bindingFlow;
const setup = firstSetup(() => void loadPage(page), (error) => failure(error, false));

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
    clearBinding();
    setup.reset();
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
  setup.reset();
  clearRows();
  list.hidden = true;
  access.hidden = true;
  login.hidden = true;
  showStatus('正在验证管理登录…');
  try {
    const status = await managementGet('status', key, null, signal);
    if (signal.aborted) return;
    if (typeof status?.bps_available !== 'boolean' ||
        typeof status.version !== 'string') throw new Error('unexpected_response');
    sessionKey = key;
    page = 1;
    await setup.open(key, status, signal);
    if (signal.aborted) return;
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
    const oauthReady = (data.bps_oauth_ready ?? data.bps_configured) === true;
    byID('bps-column').hidden = !oauthReady;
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
      if (oauthReady) renderBPS(row.insertCell(), entry, data);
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

const bindingLabels = {
  unbound: '未授权', disabled: '已授权，未启用', enabled: '已启用',
  expired: '需重新授权', unavailable: '授权状态不可用', upstream_changed: '转发地址已变更，需重新授权',
};

function renderBPS(cell, entry, data) {
  const forwardingReady = data.bps_configured === true;
  const state = entry.bps?.state ?? 'unavailable';
  const summary = document.createElement('span');
  summary.textContent = bindingLabels[state] ?? bindingLabels.unavailable;
  if (entry.bps?.expires_at) {
    const expiry = new Date(entry.bps.expires_at);
    if (!Number.isNaN(expiry.valueOf())) summary.title = `凭据有效期至 ${expiry.toLocaleString()}`;
  }
  cell.append(summary);
  if (!entry.auth_index) return;
  const actions = document.createElement('div');
  actions.className = 'binding-actions';
  const button = (label, hint, run) => {
    const control = document.createElement('button');
    control.type = 'button';
    control.textContent = label;
    control.title = hint;
    control.addEventListener('click', () => void run());
    actions.append(control);
  };
  if (entry.status !== 'disabled' && data.bps_device_ready !== false) {
    button(state === 'unbound' ? '授权' : '重新授权', '为同一账号绑定独立的 BPS 凭据。',
      () => beginBinding(entry));
  }
  if (entry.status !== 'disabled' && data.bps_browser_ready === true) {
    button('浏览器授权', '在服务方网页授权并绑定独立的 BPS 凭据。', () => beginBrowserBinding(entry));
  }
  if (state === 'disabled' && entry.status !== 'disabled' || state === 'enabled') {
    button('设置转发', '为已验证的绑定配置专用 Key 和模型。', () => setup.beginForwarding(entry.auth_index, entry.name));
  }
  if (state === 'enabled' || state === 'disabled' && forwardingReady) {
    const enabled = state === 'disabled';
    button(enabled ? '启用' : '停用', '只影响使用专用 Key 发起的 BPS 请求。',
      () => changeBinding('toggle', {auth_index: entry.auth_index, enabled}));
  }
  if (state !== 'unbound' && state !== 'unavailable') {
    button('解绑', '清除保存的 BPS 凭据。', () => {
      if (window.confirm('清除该账号的独立 BPS 授权？')) {
        return changeBinding('unbind', {auth_index: entry.auth_index});
      }
    });
  }
  cell.append(actions);
}

function clearBinding() {
  bindingFlow?.controller.abort();
  bindingFlow?.channel?.close();
  window.clearTimeout(bindingFlow?.timer);
  bindingFlow = undefined;
  byID('device-flow').hidden = true;
  byID('device-code').textContent = '';
  byID('verify-link').removeAttribute('href');
  byID('browser-flow').hidden = true;
  byID('browser-authorize-link').removeAttribute('href');
}

async function changeBinding(action, body) {
  if (!sessionKey) return;
  try {
    await managementPost(`bps/${action}`, sessionKey, body);
    await loadPage(page);
  } catch (error) {
    failure(error, false);
  }
}

async function beginBinding(entry) {
  const authIndex = entry.auth_index;
  clearBinding();
  showStatus('正在获取设备码…');
  const flow = {controller: new AbortController()};
  bindingFlow = flow;
  try {
    const result = await managementPost('bps/start', sessionKey, {auth_index: authIndex}, flow.controller.signal);
    if (bindingFlow !== flow) return;
    const verified = new URL(result.verification_uri);
    if (verified.protocol !== 'https:' || verified.username || verified.password) {
      throw new Error('unexpected_response');
    }
    byID('verify-link').href = verified.href;
    byID('device-code').textContent = result.user_code;
    byID('device-flow').hidden = false;
    showStatus('');
    const poll = async () => {
      try {
        const answer = await managementPost('bps/poll', sessionKey, {
          auth_index: authIndex, login: result.login,
        }, flow.controller.signal);
        if (bindingFlow !== flow) return;
        if (answer.status === 'pending') {
          flow.timer = window.setTimeout(poll, 1000 * (answer.interval ?? result.interval));
          return;
        }
        if (answer.status !== 'bound') throw new Error('unexpected_response');
        clearBinding();
        await loadPage(page);
        if (sessionKey) setup.beginForwarding(authIndex, entry.name);
      } catch (error) {
        if (bindingFlow !== flow) return;
        clearBinding();
        failure(error, false);
      }
    };
    flow.timer = window.setTimeout(poll, 1000 * result.interval);
  } catch (error) {
    if (bindingFlow !== flow) return;
    clearBinding();
    failure(error, false);
  }
}

async function beginBrowserBinding(entry) {
  const authIndex = entry.auth_index;
  clearBinding();
  showStatus('正在准备浏览器授权…');
  const flow = {controller: new AbortController()};
  bindingFlow = flow;
  try {
    const result = await managementPost('bps/browser/start', sessionKey, {auth_index: authIndex}, flow.controller.signal);
    if (bindingFlow !== flow) return;
    const url = new URL(result.authorization_url);
    const redirect = new URL(url.searchParams.get('redirect_uri'));
    if (url.protocol !== 'https:' || url.username || url.password || redirect.origin !== window.location.origin ||
        !/^[A-Z2-7]{26,64}$/.test(result.state) || url.searchParams.get('state') !== result.state) {
      throw new Error('bps_browser_oauth_not_configured');
    }
    flow.channel = new BroadcastChannel(`cpa-bps-oauth:${result.state}`);
    flow.channel.onmessage = async ({data}) => {
      if (bindingFlow !== flow || data?.state !== result.state) return;
      flow.channel.close();
      window.clearTimeout(flow.timer);
      byID('browser-flow').hidden = true;
      try {
        if (data.denied) throw new Error('bps_browser_authorization_denied');
        const answer = await managementPost('bps/browser/finish', sessionKey,
          {auth_index: authIndex, login: data.state, code: data.code}, flow.controller.signal);
        if (bindingFlow !== flow) return;
        if (answer.status !== 'bound') throw new Error('unexpected_response');
        clearBinding();
        await loadPage(page);
        if (sessionKey) setup.beginForwarding(authIndex, entry.name);
      } catch (error) {
        if (bindingFlow !== flow) return;
        clearBinding();
        failure(error, false);
      }
    };
    flow.timer = window.setTimeout(() => {
      if (bindingFlow !== flow) return;
      clearBinding();
      failure(new Error('bps_browser_session_expired'), false);
    }, 1000 * result.expires_in);
    byID('browser-authorize-link').href = url.href;
    byID('browser-flow').hidden = false;
    showStatus('');
  } catch (error) {
    if (bindingFlow !== flow) return;
    clearBinding();
    failure(error, false);
  }
}

function signedOut() {
  pending?.abort();
  clearBinding();
  sessionKey = '';
  setup.reset();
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
byID('cancel-binding').addEventListener('click', clearBinding);
byID('cancel-browser-binding').addEventListener('click', clearBinding);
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
