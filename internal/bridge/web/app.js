import {authStorageKey, signedInKey, rememberedKey, managementGet, managementPost} from './session.js';
import {settingsPage} from './setup.js';
import {accountCard, accountDetails} from './accounts.js';
import {catalogPage} from './catalog.js';

const byID = (id) => document.getElementById(id);
const login = byID('login');
const list = byID('diagnostics');
const access = byID('restore-access');
const previous = byID('prev');
const next = byID('next');
const keyInput = byID('key');
const submitLogin = byID('login-form').querySelector('button');
const rows = byID('rows');
const oauth = byID('oauth-dialog');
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
  ['bps_oauth_not_configured', '设备码授权暂不可用。'],
  ['bps_forwarding_not_configured', '请先在设置中添加 API 密钥。'],
  ['bps_upstream_changed', 'BPS 转发地址已变更。请确认新地址并重新授权。'],
  ['bps_reauthorization_required', '请重新授权此 BPS 账号。'],
  ['bps_device_authorization_denied', '服务方拒绝了这次设备授权。'],
  ['bps_device_session_expired', '设备码已过期，请重新开始授权。'],
  ['bps_device_authorization_failed', '无法从服务方取得设备码。'],
  ['bps_device_authorization_disabled', '服务方未开启设备码登录。请检查账号的安全设置后重试。'],
  ['bps_device_rate_limited', '服务方暂时限制申请设备码。请稍后重试。'],
  ['bps_browser_oauth_not_configured', '浏览器授权暂不可用，请使用设备码。'],
  ['bps_browser_session_expired', '浏览器授权已过期，请重新开始。'],
  ['bps_browser_authorization_denied', '服务方拒绝了这次浏览器授权。'],
  ['bps_browser_callback_invalid', '回调 URL、授权状态或授权码有误。请核对完整地址。'],
  ['bps_native_models_denied', '原生 Codex 拒绝了模型目录请求。请检查账号登录状态或稍后重试。'],
  ['bps_native_models_unavailable', '暂时无法获取原生 Codex 模型目录。'],
  ['bps_native_models_required', '账号模型目录正在自动同步，请稍后启用。'],
  ['bps_account_missing', '这个 Codex 认证文件已不存在。'],
  ['bps_binding_unavailable', '暂时无法读取独立 BPS 认证。'],
  ['bps_invalid_routing_fields', '优先级或权重超出范围。'],
  ['bps_binding_missing', '请先为该账号完成 BPS 授权。'],
  ['too_many_pending_authorizations', '待确认的授权过多，请稍后重试。'],
  ['bps_authorization_configuration_changed', '授权期间配置发生变化，请重新开始。'],
  ['bps_token_request_failed', '无法从服务方取得 BPS 凭据。'],
  ['bps_credential_save_failed', 'CPA 无法保存 BPS 凭据。'],
]);
let sessionKey = '';
let panelKey = readPanelKey();
let page = 1;
let filters = {search: '', status: ''};
let pending;
let flow;
const settings = settingsPage({notify, failure, confirm, copy});
const catalog = catalogPage(failure);
const details = accountDetails({failure, notify, onUpdate: () => loadPage(page)});
const cardActions = {
  details: (entry) => void details.open(entry, sessionKey),
  authorize: openOAuth, confirm, change: changeBinding,
};

function readPanelKey() {
  try {
    return rememberedKey(window.localStorage, window.location);
  } catch {
    return '';
  }
}

function notify(text, error = false) {
  const container = document.querySelector('dialog[open] .toasts') ?? byID('toasts');
  const toast = document.createElement('div');
  toast.className = 'toast';
  toast.dataset.kind = error ? 'error' : 'success';
  toast.setAttribute('role', error ? 'alert' : 'status');
  const label = document.createElement('span');
  label.textContent = text;
  const close = control('×', () => toast.remove());
  close.setAttribute('aria-label', '关闭提示');
  toast.append(label, close);
  container.replaceChildren(toast);
  window.setTimeout(() => toast.remove(), error ? 7500 : 4500);
}

function confirm(text) {
  const dialog = byID('confirm-dialog');
  byID('confirm-title').textContent = text;
  dialog.returnValue = '';
  dialog.showModal();
  return new Promise((resolve) => dialog.addEventListener('close', () => resolve(dialog.returnValue === 'confirm'), {once: true}));
}

async function copy(value, success) {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
    } else {
      const field = document.createElement('textarea');
      field.className = 'clipboard-field';
      field.value = value;
      (document.querySelector('dialog[open]') ?? document.body).append(field);
      field.select();
      try {
        if (!document.execCommand('copy')) throw new Error('clipboard');
      } finally {
        field.remove();
      }
    }
    notify(success);
  } catch {
    notify('无法访问剪贴板。', true);
  }
}

function beginRequest() {
  pending?.abort();
  pending = new AbortController();
  return pending.signal;
}

function signedOut() {
  pending?.abort();
  clearBinding(false);
  sessionKey = '';
  settings.reset();
  catalog.reset();
  details.close();
  list.hidden = true;
  list.removeAttribute('aria-busy');
  byID('navigation').hidden = true;
  access.hidden = true;
  rows.replaceChildren();
  login.hidden = false;
}

function failure(error, loginRequest = false) {
  const code = error.message;
  if (code === 'access' || code === 'key' || loginRequest) {
    signedOut();
    access.hidden = code !== 'access';
    login.hidden = code === 'access' || code === 'plugin';
  }
  notify(errors.get(code) ?? '无法完成管理请求。请检查连接后重试。', true);
}

function displayPage() {
  if (!sessionKey) return;
  const path = window.location.pathname;
  const showSettings = path.endsWith('/settings.html');
  const showCatalog = path.endsWith('/models.html');
  const showAccounts = !showSettings && !showCatalog;
  byID('accounts-link').setAttribute('aria-current', showAccounts ? 'page' : 'false');
  byID('settings-link').setAttribute('aria-current', showSettings ? 'page' : 'false');
  byID('catalog-link').setAttribute('aria-current', showCatalog ? 'page' : 'false');
  document.querySelector('main').scrollTop = 0;
  details.close();
  list.hidden = !showAccounts;
  if (!showAccounts) pending?.abort();
  if (showSettings) void settings.load(sessionKey);
  else settings.reset();
  if (showCatalog) void catalog.open(sessionKey);
  else catalog.reset();
  if (showAccounts) void loadPage(page);
}

function navigate(link) {
  if (window.location.href !== link.href) history.pushState(null, '', link.href);
  displayPage();
}

async function connect(key) {
  signedOut();
  login.hidden = true;
  const signal = beginRequest();
  byID('loading').hidden = false;
  try {
    const status = await managementGet('status', key, null, signal);
    if (signal.aborted) return;
    if (typeof status?.bps_available !== 'boolean' || typeof status.version !== 'string') {
      throw new Error('unexpected_response');
    }
    sessionKey = key;
    page = 1;
    byID('navigation').hidden = false;
    displayPage();
  } catch (error) {
    if (!signal.aborted) failure(error, true);
  } finally {
    byID('loading').hidden = true;
    submitLogin.disabled = false;
  }
}

async function loadPage(requestedPage) {
  if (!sessionKey || list.hidden) return;
  const signal = beginRequest();
  const query = new URLSearchParams({page: String(requestedPage)});
  if (filters.search) query.set('q', filters.search);
  if (filters.status) query.set('status', filters.status);
  list.setAttribute('aria-busy', 'true');
  try {
    const data = await managementGet('accounts', sessionKey, query, signal);
    if (signal.aborted) return;
    if (!Array.isArray(data?.accounts) || !Number.isInteger(data.page) ||
        !Number.isInteger(data.pages) || !Number.isInteger(data.total)) {
      throw new Error('unexpected_response');
    }
    page = data.page;
    rows.replaceChildren(...data.accounts.map((entry) => accountCard(entry, data, cardActions)));
    byID('empty').hidden = data.total !== 0;
    byID('auth-file-total').textContent = `${data.total} 个认证文件`;
    byID('page-summary').textContent = `共 ${data.total} 项 · 第 ${page} / ${data.pages} 页`;
    previous.disabled = page <= 1;
    next.disabled = page >= data.pages;
  } catch (error) {
    if (!signal.aborted) failure(error);
  } finally {
    list.removeAttribute('aria-busy');
  }
}

function control(label, run) {
  const button = document.createElement('button');
  button.type = 'button';
  button.textContent = label;
  button.addEventListener('click', run);
  return button;
}

async function changeBinding(action, body, message) {
  try {
    await managementPost(`bps/${action}`, sessionKey, body);
    notify(message);
    await loadPage(page);
  } catch (error) {
    failure(error);
  }
}

function clearBinding(cancel = true) {
  const current = flow;
  flow = undefined;
  current?.controller?.abort();
  window.clearTimeout(current?.timer);
  if (cancel && sessionKey && current?.login) {
    void managementPost('bps/cancel', sessionKey, {auth_index: current.index, login: current.login}).catch(() => {});
  }
  if (oauth.open) oauth.close();
  byID('device-flow').hidden = true;
  byID('browser-flow').hidden = true;
  byID('device-code').textContent = '';
  byID('callback-url').value = '';
  byID('verify-link').removeAttribute('href');
  byID('browser-authorize-link').removeAttribute('href');
}

function openOAuth(entry, data) {
  clearBinding();
  flow = {index: entry.auth_index};
  byID('oauth-account').textContent = entry.name;
  byID('oauth-choices').hidden = false;
  byID('choose-browser').disabled = !data.bps_browser_ready;
  byID('choose-device').disabled = !data.bps_device_ready;
  byID('oauth-progress').hidden = true;
  oauth.showModal();
}

function authorizationURL(value) {
  const url = new URL(value);
  if (url.protocol !== 'https:' || url.username || url.password) throw new Error('unexpected_response');
  return url;
}

async function startOAuth(browser) {
  const current = flow;
  current.controller = new AbortController();
  const {signal} = current.controller;
  const key = sessionKey;
  const busy = byID('oauth-progress');
  byID('oauth-choices').hidden = true;
  busy.hidden = false;
  busy.textContent = browser ? '正在准备授权链接…' : '正在申请设备码…';
  try {
    const result = await managementPost(browser ? 'bps/browser/start' : 'bps/start', key, {auth_index: current.index}, signal);
    if (flow !== current) return;
    current.login = browser ? result.state : result.login;
    if (!current.login) throw new Error('unexpected_response');
    if (browser) {
      byID('browser-authorize-link').href = authorizationURL(result.authorization_url).href;
      byID('browser-flow').hidden = false;
      current.timer = window.setTimeout(() => failOAuth(current, new Error('bps_browser_session_expired')), 1000 * result.expires_in);
    } else {
      byID('verify-link').href = authorizationURL(result.verification_uri).href;
      byID('device-code').textContent = result.user_code;
      byID('device-flow').hidden = false;
      const poll = async () => {
        try {
          const result = await managementPost('bps/poll', key, {auth_index: current.index, login: current.login}, signal);
          if (flow !== current) return;
          if (result.status === 'pending') current.timer = window.setTimeout(poll, 1000 * result.interval);
          else await finishOAuth(result);
        } catch (error) {
          failOAuth(current, error);
        }
      };
      current.timer = window.setTimeout(poll, 1000 * result.interval);
    }
  } catch (error) {
    failOAuth(current, error);
  } finally {
    if (flow === current) busy.hidden = true;
  }
}

function failOAuth(current, error) {
  if (flow !== current) return;
  window.clearTimeout(current.timer);
  byID('device-flow').hidden = true;
  byID('browser-flow').hidden = true;
  byID('oauth-choices').hidden = false;
  failure(error);
}

async function finishOAuth(result) {
  if (result.status !== 'bound') throw new Error('unexpected_response');
  clearBinding(false);
  notify('BPS 账号授权完成。');
  await loadPage(page);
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
byID('cancel-binding').addEventListener('click', () => clearBinding());
oauth.addEventListener('cancel', (event) => { event.preventDefault(); clearBinding(); });
byID('choose-browser').addEventListener('click', () => void startOAuth(true));
byID('choose-device').addEventListener('click', () => void startOAuth(false));
byID('copy-device-code').addEventListener('click', () => void copy(byID('device-code').textContent, '已复制设备码。'));
byID('callback-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const current = flow;
  const field = byID('callback-url');
  const button = event.submitter;
  button.disabled = true;
  try {
    const result = await managementPost('bps/browser/finish', sessionKey, {
      auth_index: current.index, login: current.login, callback_url: field.value.trim(),
    }, current.controller.signal);
    if (flow === current) await finishOAuth(result);
  } catch (error) {
    if (flow !== current) return;
    if (error.message === 'bps_browser_callback_invalid') failure(error);
    else failOAuth(current, error);
  } finally {
    field.value = '';
    button.disabled = false;
  }
});
byID('refresh').addEventListener('click', () => void loadPage(page));
previous.addEventListener('click', () => void loadPage(page - 1));
next.addEventListener('click', () => void loadPage(page + 1));
for (const link of [byID('accounts-link'), byID('settings-link'), byID('catalog-link')]) {
  link.addEventListener('click', (event) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    navigate(link);
  });
}
window.addEventListener('popstate', () => displayPage());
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
