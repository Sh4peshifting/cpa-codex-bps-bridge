import {managementGet} from './session.js';

const el = (id) => document.getElementById(id);
const labels = {
  client_id: 'OAuth 客户端 ID', pkce: 'PKCE 校验方式', authorization_url: '浏览器授权地址', browser_redirect_url: '浏览器回调地址',
  device_url: '设备码申请地址', device_poll_url: '设备码轮询地址', device_verification_url: '设备码验证页面',
  device_redirect_url: '设备码交换回调', token_url: 'Token 交换地址', websocket_url: 'BPS WebSocket 地址',
  models_url: '原生 Codex 模型目录地址',
};

export function catalogPage(failure) {
  const panel = el('catalog');
  let scope;
  let inFlight;
  let timer;
  let page = 1;
  let query = '';
  let key = '';

  function reset() {
    scope?.abort();
    inFlight?.abort();
    window.clearTimeout(timer);
    key = '';
    panel.hidden = true;
  }

  async function open(sessionKey) {
    reset();
    key = sessionKey;
    scope = new AbortController();
    const {signal} = scope;
    panel.hidden = false;
    page = 1;
    query = '';
    el('model-query').value = '';
    el('models').replaceChildren();
    el('bps-config').replaceChildren();
    el('model-updated').textContent = '';
    el('model-pagination').hidden = true;
    el('model-status').textContent = '正在读取模型目录…';
    void load(1);
    try {
      const settings = await managementGet('setup', key, null, signal);
      if (signal.aborted) return;
      for (const [name, label] of Object.entries(labels)) {
        const term = document.createElement('dt');
        const value = document.createElement('dd');
        term.textContent = label;
        value.textContent = settings.configuration[name] || '—';
        el('bps-config').append(term, value);
      }
    } catch (error) {
      if (!signal.aborted) failure(error);
    }
  }

  async function load(requestedPage) {
    window.clearTimeout(timer);
    inFlight?.abort();
    inFlight = new AbortController();
    const {signal} = inFlight;
    try {
      const parameters = new URLSearchParams({page: requestedPage, page_size: 20});
      if (query) parameters.set('q', query);
      const reply = await managementGet('models', key, parameters, signal);
      if (signal.aborted) return;
      page = reply.page;
      el('models').replaceChildren(...reply.models.map(modelRow));
      el('model-updated').textContent = reply.synced_accounts
        ? `更新于 ${new Date(reply.updated_at).toLocaleString()}` : '';
      el('model-status').textContent = reply.accounts === 0 ? '授权 BPS 账号后将自动获取模型。'
        : reply.synced_accounts === 0 ? '正在等候首次自动同步。'
          : `${reply.total} 个${query ? '匹配' : '候选'}模型 · 已同步 ${reply.synced_accounts} / ${reply.accounts} 个账号`;
      el('model-pagination').hidden = reply.pages <= 1;
      el('model-page-summary').textContent = `第 ${page} / ${reply.pages} 页`;
      el('model-prev').disabled = page <= 1;
      el('model-next').disabled = page >= reply.pages;
    } catch (error) {
      if (!signal.aborted) {
        el('model-status').textContent = '暂时无法读取模型目录。';
        failure(error);
      }
    } finally {
      if (!signal.aborted && !panel.hidden) {
        timer = window.setTimeout(() => void load(page), 15000);
      }
    }
  }

  el('model-search').addEventListener('submit', (event) => {
    event.preventDefault();
    query = el('model-query').value.trim();
    void load(1);
  });
  el('model-prev').addEventListener('click', () => void load(page - 1));
  el('model-next').addEventListener('click', () => void load(page + 1));
  return {open, reset};
}

function modelRow(model) {
  const row = document.createElement('li');
  const name = document.createElement('code');
  const detail = document.createElement('span');
  const count = document.createElement('span');
  name.textContent = model.id;
  detail.className = 'muted';
  detail.textContent = [model.name !== model.id && model.name, model.efforts?.join(' / ')].filter(Boolean).join(' · ');
  count.className = 'muted model-account-count';
  count.textContent = `${model.accounts} 个账号`;
  row.append(name, detail, count);
  return row;
}
