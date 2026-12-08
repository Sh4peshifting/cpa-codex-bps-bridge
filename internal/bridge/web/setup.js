import {managementGet, managementPatch, managementPost} from './session.js';

const el = (id) => document.getElementById(id);
const keyPrefix = 'bps-api-key-';
const labels = {
  client_id: 'OAuth 客户端 ID', pkce: 'PKCE 校验方式', authorization_url: '浏览器授权地址', browser_redirect_url: '浏览器回调地址',
  device_url: '设备码申请地址', device_poll_url: '设备码轮询地址', device_verification_url: '设备码验证页面',
  device_redirect_url: '设备码交换回调', token_url: 'Token 交换地址', websocket_url: 'BPS WebSocket 地址',
  models_url: '原生 Codex 模型目录地址',
};

function button(label, run) {
  const control = document.createElement('button');
  control.type = 'button';
  control.textContent = label;
  control.addEventListener('click', run);
  return control;
}

export function settingsPage({notify, failure, confirm, copy}) {
  const panel = el('settings');
  const keyDialog = el('key-dialog');
  const account = el('model-account');
  let session = '';
  let scope;
  let modelRead;
  let idEditing = '';
  let keys = new Map();
  let accountPage = 1;

  function reset() {
    scope?.abort();
    modelRead?.abort();
    session = '';
    keys.clear();
    el('test-key').value = '';
    el('test-output').textContent = '';
    el('test-output').hidden = true;
    panel.hidden = true;
    if (keyDialog.open) keyDialog.close();
    for (const id of ['api-keys', 'models', 'model-candidates', 'model-account', 'bps-config', 'model-mappings', 'effort-mappings']) {
      el(id).replaceChildren();
    }
  }

  async function load(key, selected) {
    reset();
    session = key;
    scope = new AbortController();
    const {signal} = scope;
    panel.hidden = false;
    panel.setAttribute('aria-busy', 'true');
    try {
      const [setup, config] = await Promise.all([
        managementGet('setup', key, null, signal),
        managementGet('config', key, null, signal),
      ]);
      if (signal.aborted) return;
      el('forwarding').checked = setup.enabled;
      renderKeys(config);
      for (const [name, label] of Object.entries(labels)) {
        const term = document.createElement('dt');
        const value = document.createElement('dd');
        term.textContent = label;
        value.textContent = setup.configuration[name] || '—';
        el('bps-config').append(term, value);
      }
      for (const kind of ['model', 'effort']) {
        for (const [from, to] of Object.entries(setup[`${kind}_mappings`] ?? {})) {
          addMapping(kind, from, to);
        }
      }
      await loadAccounts(1, selected);
    } catch (error) {
      if (!signal.aborted) failure(error);
    } finally {
      if (!signal.aborted) panel.removeAttribute('aria-busy');
    }
  }

  function renderKeys(config) {
    keys = new Map(Object.entries(config ?? {})
      .filter(([name, value]) => /^bps-api-key-[a-f0-9]{32}$/.test(name) && typeof value === 'string')
      .map(([name, value]) => [name.slice(keyPrefix.length), value]));
    el('legacy-key').hidden = !config?.['bps-key-sha256'];
    const rows = el('api-keys');
    rows.replaceChildren();
    for (const [id, key] of keys) {
      const row = document.createElement('div');
      row.className = 'key-row';
      const value = document.createElement('code');
      value.textContent = `${key.slice(0, 8)}••••••••${key.slice(-4)}`;
      const actions = document.createElement('div');
      actions.className = 'actions';
      actions.append(button('复制', () => void copy(key, '已复制 API 密钥。')),
        button('编辑', () => editKey(id)), button('删除', async () => {
          if (await confirm('删除这个 API 密钥？')) await saveKey({[keyPrefix + id]: null}, '已删除 API 密钥。');
        }));
      row.append(value, actions);
      rows.append(row);
    }
    if (keys.size === 0) {
      const empty = document.createElement('p');
      empty.className = 'muted';
      empty.textContent = '暂无可管理的 API 密钥。';
      rows.append(empty);
    }
  }

  function editKey(id = '') {
    idEditing = id;
    el('key-dialog-title').textContent = id ? '编辑密钥' : '添加密钥';
    el('api-key-value').value = keys.get(id) ?? '';
    keyDialog.showModal();
  }

  async function saveKey(patch, message) {
    if (!session) return;
    const {signal} = scope;
    try {
      await managementPatch('config', session, patch, signal);
      const config = await managementGet('config', session, null, signal);
      if (signal.aborted) return;
      renderKeys(config);
      if (keyDialog.open) keyDialog.close();
      notify(message);
    } catch (error) {
      if (!signal.aborted) failure(error);
    }
  }

  async function loadAccounts(page, selected) {
    const {signal} = scope;
    const response = await managementGet('accounts', session, new URLSearchParams({page, status: 'active'}), signal);
    if (signal.aborted) return;
    accountPage = response.page;
    account.replaceChildren(new Option('选择账号', ''));
    for (const entry of response.accounts) {
      if (['enabled', 'disabled'].includes(entry.bps?.state)) account.add(new Option(entry.name, entry.auth_index));
    }
    if (selected && ![...account.options].some((option) => option.value === selected.index)) {
      account.add(new Option(selected.name, selected.index));
    }
    account.value = selected?.index ?? '';
    if (!account.value) account.selectedIndex = account.options.length > 1 ? 1 : 0;
    el('model-prev').disabled = accountPage <= 1;
    el('model-next').disabled = accountPage >= response.pages;
    await loadModels(false);
  }

  async function loadModels(refresh) {
    modelRead?.abort();
    modelRead = new AbortController();
    const {signal} = modelRead;
    const index = account.value;
    const sync = el('sync-models');
    const output = el('model-status');
    sync.disabled = true;
    if (!refresh) {
      el('models').replaceChildren();
      el('model-candidates').replaceChildren();
      output.textContent = index ? '正在读取模型目录…' : '请选择已授权账号。';
    }
    if (!index) return;
    try {
      const query = {auth_index: index};
      const result = refresh ? await managementPost('models', session, query, signal) :
        await managementGet('models', session, new URLSearchParams(query), signal);
      if (signal.aborted) return;
      const items = result.catalog?.models ?? [];
      el('models').replaceChildren(...items.map((model) => {
        const row = document.createElement('li');
        const name = document.createElement('code');
        name.textContent = model.id;
        const detail = document.createElement('span');
        detail.className = 'muted';
        detail.textContent = [model.name !== model.id && model.name, model.efforts?.join(' / ')].filter(Boolean).join(' · ');
        row.append(name, detail);
        return row;
      }));
      el('model-candidates').replaceChildren(...items.map(({id}) => new Option(id, id)));
      output.textContent = result.catalog
        ? `${items.length} 个候选模型 · ${new Date(result.catalog.fetched_at).toLocaleString()}`
        : '尚未获取模型目录。';
      if (refresh) notify('已从原生 Codex 获取模型目录。');
      if (!el('test-model').value && items.length > 0) el('test-model').value = items[0].id;
    } catch (error) {
      if (!signal.aborted) {
        if (!refresh) output.textContent = '无法读取模型目录。';
        failure(error);
      }
    } finally {
      if (!signal.aborted) sync.disabled = false;
    }
  }

  function addMapping(kind, from = '', to = '') {
    const row = document.createElement('div');
    row.className = 'mapping-row';
    const source = document.createElement('input');
    const destination = document.createElement('input');
    source.placeholder = kind === 'model' ? '客户端模型 ID' : '请求思考强度';
    destination.placeholder = kind === 'model' ? '上游模型 ID' : '上游思考强度';
    for (const [input, value] of [[source, from], [destination, to]]) {
      input.value = value;
      input.maxLength = 128;
      input.required = true;
      input.setAttribute('aria-label', input.placeholder);
    }
    destination.setAttribute('list', kind === 'model' ? 'model-candidates' : 'effort-candidates');
    if (kind === 'effort') source.setAttribute('list', 'effort-candidates');
    row.append(source, destination, button('移除', () => row.remove()));
    el(`${kind}-mappings`).append(row);
  }

  el('add-api-key').addEventListener('click', () => editKey());
  el('close-key').addEventListener('click', () => keyDialog.close());
  keyDialog.addEventListener('close', () => { el('api-key-value').value = ''; });
  el('generate-key').addEventListener('click', async () => {
    try {
      const {key} = await managementPost('setup/key', session, {}, scope.signal);
      if (keyDialog.open) el('api-key-value').value = key;
    } catch (error) {
      failure(error);
    }
  });
  el('api-key-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const value = el('api-key-value').value.trim();
    if (!/^[A-Za-z0-9._~+/=-]{32,256}$/.test(value)) {
      notify('请输入 32 至 256 位 URL 安全字符。', true);
      return;
    }
    if ([...keys].some(([id, other]) => id !== idEditing && other === value)) {
      notify('这个 API 密钥已存在。', true);
      return;
    }
    const id = idEditing || Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join('');
    const submit = event.submitter;
    submit.disabled = true;
    try {
      await saveKey({[keyPrefix + id]: value}, '已保存 API 密钥。');
    } finally {
      submit.disabled = false;
    }
  });
  el('remove-legacy-key').addEventListener('click', async () => {
    if (await confirm('删除旧版 API 密钥？')) await saveKey({'bps-key-sha256': null}, '已删除旧版密钥。');
  });
  el('forwarding').addEventListener('change', async ({target}) => {
    const enabled = target.checked;
    target.disabled = true;
    try {
      await managementPatch('config', session, {'bps-enabled': enabled}, scope.signal);
      notify(enabled ? '已启用 BPS 转发。' : '已停用 BPS 转发。');
    } catch (error) {
      target.checked = !enabled;
      failure(error);
    } finally {
      target.disabled = false;
    }
  });
  for (const kind of ['model', 'effort']) {
    el(`add-${kind}-mapping`).addEventListener('click', () => addMapping(kind));
  }
  el('mapping-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const patch = {};
    for (const kind of ['model', 'effort']) {
      const mapping = Object.create(null);
      for (const row of el(`${kind}-mappings`).children) {
        const [from, to] = [...row.querySelectorAll('input')].map((input) => input.value.trim());
        const valid = kind === 'model' ? /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/ : /^(none|minimal|low|medium|high|xhigh|max|ultra)$/;
        if (!valid.test(from) || !valid.test(to) || from in mapping || Object.keys(mapping).length === 100) {
          notify('映射值无效、重复或超过 100 条。', true);
          return;
        }
        mapping[from] = to;
      }
      patch[`bps-${kind}-mappings`] = mapping;
    }
    const submit = event.submitter;
    submit.disabled = true;
    try {
      await managementPatch('config', session, patch, scope.signal);
      notify('已保存映射。');
    } catch (error) {
      failure(error);
    } finally {
      submit.disabled = false;
    }
  });
  el('test-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const key = el('test-key').value.trim();
    const model = el('test-model').value.trim();
    const output = el('test-output');
    const send = event.submitter;
    const pageSignal = scope.signal;
    const signal = AbortSignal.any([pageSignal, AbortSignal.timeout(120_000)]);
    el('test-key').value = '';
    output.textContent = '';
    output.hidden = true;
    send.disabled = true;
    try {
      if (!/^[A-Za-z0-9._~+/=-]{32,256}$/.test(key)) throw new Error('请输入 BPS API 密钥。');
      const catalog = await callerFetch('/v1/models', key, signal);
      if (!catalog.ok || !(await catalog.json()).data?.some((item) => item.id === model && item.owned_by === 'cpa-bps')) {
        throw new Error('API 密钥或 BPS 模型不可用。请核对转发开关和账号状态。');
      }
      await streamTest(key, model, el('test-prompt').value, signal, (text) => {
        output.textContent = text;
        output.hidden = false;
      });
      notify('BPS 测试完成。');
    } catch (error) {
      if (!pageSignal.aborted && !panel.hidden) {
        notify(error instanceof TypeError ? '无法读取 CPA 测试响应。' : error.message, true);
      }
    } finally {
      send.disabled = false;
    }
  });
  account.addEventListener('change', () => void loadModels(false));
  el('sync-models').addEventListener('click', () => void loadModels(true));
  el('model-prev').addEventListener('click', () => void loadAccounts(accountPage - 1).catch(failure));
  el('model-next').addEventListener('click', () => void loadAccounts(accountPage + 1).catch(failure));
  return {load, reset};
}

function callerFetch(path, key, signal, body) {
  const headers = {Authorization: `Bearer ${key}`, Accept: body ? 'text/event-stream' : 'application/json'};
  if (body) headers['Content-Type'] = 'application/json';
  return fetch(path, {method: body ? 'POST' : 'GET', body: body ? JSON.stringify(body) : undefined,
    headers, signal, credentials: 'same-origin', redirect: 'manual', cache: 'no-store', referrerPolicy: 'no-referrer'});
}

async function streamTest(key, model, input, signal, display) {
  const response = await callerFetch('/v1/responses', key, signal, {model, input, stream: true});
  if (!response.ok || !response.headers.get('content-type')?.includes('text/event-stream') || !response.body) {
    throw new Error(`CPA 返回了非 SSE 响应（HTTP ${response.status}）。`);
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let pending = '';
  let text = '';
  try {
    for (;;) {
      const {value, done} = await reader.read();
      if (done) throw new Error('SSE 已断开，未收到完成事件。');
      pending += decoder.decode(value, {stream: true});
      for (let separator; (separator = /\r?\n\r?\n/.exec(pending));) {
        const packet = pending.slice(0, separator.index);
        pending = pending.slice(separator.index + separator[0].length);
        const data = packet.split(/\r?\n/).filter((line) => line.startsWith('data:')).map((line) => line.slice(5).replace(/^ /, '')).join('\n');
        if (!data || data === '[DONE]') continue;
        let event;
        try { event = JSON.parse(data); }
        catch { throw new Error('CPA 返回了无效的 SSE 事件。'); }
        if (event.type === 'response.output_text.delta' && typeof event.delta === 'string') {
          text = (text + event.delta).slice(0, 1 << 20);
          display(text);
        }
        if (event.error || ['error', 'response.failed', 'response.incomplete'].includes(event.type)) {
          const code = event.error?.code ?? event.code;
          throw new Error(typeof code === 'string' && /^[a-z0-9_]{1,80}$/i.test(code) ? `CPA 返回错误 ${code}。` : 'BPS 流返回错误。');
        }
        if (event.type === 'response.completed' && event.response?.status === 'completed') {
          if (!text.trim()) {
            const output = event.response.output?.flatMap((item) => item.type === 'message' ? item.content ?? [] : []) ?? [];
            const finalText = output.filter((part) => part.type === 'output_text').map((part) => part.text).join('');
            text = finalText.slice(0, 1 << 20);
            display(text);
          }
          if (!text.trim()) throw new Error('BPS 已完成，但没有返回非空文本。');
          return;
        }
      }
      if (pending.length > 2 << 20) throw new Error('CPA SSE 事件超过测试页大小限制。');
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
}
