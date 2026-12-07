import {managementGet, managementPatch, managementPost} from './session.js';

const byID = (id) => document.getElementById(id);
const fieldSpecs = [
  ['bps-device-flow', '设备码协议', {rfc8628: 'RFC 8628', 'bps-pkce': 'BPS 设备码 / PKCE'}],
  ['bps-verification-mode', 'Token 验证方式', {introspection: 'Introspection', jwt: '签名 JWT / JWKS'}],
  ['bps-client-id', 'OAuth Client ID'], ['bps-audience', '预期 Audience'],
  ['bps-device-url', '设备码地址'], ['bps-device-poll-url', '设备码轮询地址'],
  ['bps-device-verification-url', '授权验证页'], ['bps-oauth-redirect-url', 'OAuth 回调地址'],
  ['bps-token-url', 'Token 交换地址'], ['bps-oauth-issuer', '预期签发方（Issuer）'],
  ['bps-jwks-url', '签名公钥地址（JWKS）'], ['bps-introspection-url', 'Introspection 地址'],
  ['bps-websocket-url', 'BPS WebSocket 地址'],
];
const labels = new Map([...fieldSpecs, ['bps-models', '允许的模型'], ['bps-key-sha256', '专用 CPA Key']]);
const pkceFields = ['bps-device-poll-url', 'bps-device-verification-url', 'bps-oauth-redirect-url'];
const baseRequired = ['bps-client-id', 'bps-audience', 'bps-device-url', 'bps-token-url', 'bps-websocket-url'];

function option(value, text = value) {
  return new Option(text, value);
}

function feedback(id, message, bad = false) {
  const node = byID(id);
  node.hidden = !message;
  node.textContent = message;
  node.classList.toggle('error', bad);
}

export function firstSetup(onSaved, onManagementError) {
  const panel = byID('setup');
  const test = byID('test-call');
  const presetControl = byID('preset');
  const models = byID('setup-models');
  const testModel = byID('test-model');
  const testKey = byID('test-key');
  const revealKey = byID('generated-key');
  const saveButton = byID('save-setup');
  const generateButton = byID('generate-key');
  const sendButton = byID('send-test');
  const missing = byID('setup-missing');
  const inputs = new Map();
  for (const [id, title, choices] of fieldSpecs) {
    const label = document.createElement('label');
    label.textContent = title;
    const input = document.createElement(choices ? 'select' : 'input');
    input.id = id;
    if (choices) input.replaceChildren(...Object.entries(choices).map(([value, name]) => option(value, name)));
    else input.maxLength = 2048;
    label.append(input);
    byID('setup-fields').append(label);
    inputs.set(id, input);
  }

  let session;
  let presets;
  let savedKey;
  let generated;
  let generatedIsActive;
  let savedModels;

  function renderFields(fields) {
    for (const [name, input] of inputs) {
      input.value = fields[name] ?? (input instanceof HTMLSelectElement ? input.options[0].value : '');
    }
    models.value = (fields['bps-models'] ?? []).join(', ');
    const selected = presets.find((preset) => preset.id === presetControl.value);
    byID('preset-models').replaceChildren(...(selected?.fields['bps-models'] ?? []).map((model) => option(model)));
    byID('preset-status').textContent = !selected ? '' : selected.ready ? '预设已包含服务方批准的参数。' : '请填入服务方批准的参数。';
    checkFields();
  }

  function describeMissing(fields) {
    missing.textContent = fields.length ? `还需填写 ${fields.map((name) => labels.get(name) ?? name).join('、')}` : '';
  }

  function checkFields() {
    const pkce = inputs.get('bps-device-flow').value === 'bps-pkce';
    const jwt = inputs.get('bps-verification-mode').value === 'jwt';
    for (const id of pkceFields) inputs.get(id).parentElement.hidden = !pkce;
    inputs.get('bps-jwks-url').parentElement.hidden = !jwt;
    inputs.get('bps-introspection-url').parentElement.hidden = jwt;
    const required = [...baseRequired, ...(pkce ? pkceFields : []),
      ...(jwt ? ['bps-oauth-issuer', 'bps-jwks-url'] : ['bps-introspection-url'])];
    const absent = required.filter((id) => !inputs.get(id).value.trim());
    if (!models.value.split(/[\s,，]+/).some(Boolean)) absent.push('bps-models');
    if (!savedKey && !generated) absent.push('bps-key-sha256');
    describeMissing(absent);
  }

  function hideKey() {
    byID('key-reveal').hidden = true;
    revealKey.value = '';
  }

  function reset() {
    session?.controller.abort();
    session = undefined;
    panel.hidden = true;
    test.hidden = true;
    testKey.value = '';
    generated = undefined;
    generatedIsActive = false;
    savedKey = false;
    savedModels = [];
    hideKey();
    for (const button of [saveButton, generateButton, sendButton]) button.disabled = false;
    for (const id of ['setup-result', 'test-result', 'test-output']) feedback(id, '');
  }

  function updateKeyState() {
    byID('key-state').textContent = generated && !generatedIsActive ? '新 Key 待保存，保存后替换原 Key。' :
      savedKey ? '已配置专用 Key' : '尚未生成专用 Key';
    testKey.placeholder = generatedIsActive ? '留空使用本页生成的 Key' : '输入已保存的专用 Key';
  }

  function updateTestModels(list) {
    const selected = testModel.value;
    savedModels = list;
    testModel.replaceChildren(...list.map((name) => option(name)));
    if (list.includes(selected)) testModel.value = selected;
    test.hidden = list.length === 0;
  }

  async function open(key, status, signal) {
    reset();
    const state = {key, controller: new AbortController()};
    session = state;
    const data = await managementGet('setup', key, null, signal);
    if (session !== state || signal.aborted) return;
    presets = data.presets;
    savedKey = data.key_configured;
    presetControl.replaceChildren(option('', '自定义'), ...presets.map((preset) => option(preset.id, preset.label)));
    presetControl.value = data.fields['bps-preset'];
    byID('setup-enabled').checked = status.bps_available || !status.bps_configured;
    renderFields(data.fields);
    updateKeyState();
    updateTestModels(status.bps_configured ? data.fields['bps-models'] : []);
    panel.hidden = false;
    panel.open = !status.bps_configured;
  }

  presetControl.addEventListener('change', () => {
    const preset = presets.find((item) => item.id === presetControl.value);
    if (preset) renderFields(preset.fields);
    else {
      byID('preset-status').textContent = '';
      byID('preset-models').replaceChildren();
      checkFields();
    }
  });
  byID('setup-form').addEventListener('input', checkFields);
  generateButton.addEventListener('click', async () => {
    if (!session) return;
    const state = session;
    generateButton.disabled = true;
    try {
      const key = await managementPost('setup/key', state.key, {}, state.controller.signal);
      if (session !== state) return;
      if (!/^[a-f0-9]{64}$/.test(key.digest) || !/^cpa-bps-[a-zA-Z0-9_-]{43}$/.test(key.key)) throw new Error('unexpected_response');
      generated = key;
      generatedIsActive = false;
      revealKey.value = key.key;
      byID('key-reveal').hidden = false;
      revealKey.select();
      updateKeyState();
      checkFields();
    } catch (error) {
      if (session === state) onManagementError(error);
    } finally {
      if (session === state) generateButton.disabled = false;
    }
  });
  byID('hide-generated-key').addEventListener('click', hideKey);
  byID('copy-generated-key').addEventListener('click', async () => {
    if (!revealKey.value) return;
    try {
      await navigator.clipboard.writeText(revealKey.value);
      hideKey();
    } catch {
      revealKey.select();
      feedback('setup-result', '请复制已选中的 Key，然后隐藏。');
    }
  });

  byID('setup-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    if (!session) return;
    const state = session;
    const signal = state.controller.signal;
    saveButton.disabled = true;
    generateButton.disabled = true;
    feedback('setup-result', '正在验证配置…');
    const draft = Object.fromEntries([...inputs].map(([name, input]) => [name, input.value.trim()]));
    draft['bps-preset'] = presetControl.value;
    draft['bps-enabled'] = byID('setup-enabled').checked;
    draft['bps-models'] = models.value.trim().split(/[\s,，]+/).filter(Boolean);
    if (draft['bps-device-flow'] !== 'bps-pkce') {
      draft['bps-device-poll-url'] = '';
      draft['bps-oauth-redirect-url'] = '';
    }
    if (generated && !generatedIsActive) draft['bps-key-sha256'] = generated.digest;
    try {
      const validation = await managementPost('setup/validate', state.key, draft, signal);
      if (session !== state) return;
      if (validation.missing?.length) {
        describeMissing(validation.missing);
        feedback('setup-result', '请补齐缺少的字段。', true);
        return;
      }
      if (!validation.patch || !validation.revision) throw new Error('unexpected_response');
      await managementPatch('config', state.key, validation.patch, signal);
      feedback('setup-result', '配置已保存，正在确认 CPA 热加载…');
      if (!await waitForReload(state.key, validation.revision, signal)) {
        if (session === state) {
          feedback('setup-result', '配置已保存，但 CPA 未报告新配置生效。请检查宿主日志并重试保存。', true);
        }
        return;
      }
      if (session !== state) return;
      savedKey = true;
      if (generated) generatedIsActive = true;
      updateKeyState();
      updateTestModels(validation.patch['bps-models']);
      feedback('setup-result', '配置已生效。请选择 Codex 文件进行授权并启用。');
      onSaved();
    } catch (error) {
      if (session !== state) return;
      if (error.message === 'key' || error.message === 'access') onManagementError(error);
      else feedback('setup-result', error.detail || '无法保存配置，请检查表单和 CPA 管理接口后重试。', true);
    } finally {
      if (session === state) {
        saveButton.disabled = false;
        generateButton.disabled = false;
      }
    }
  });

  byID('test-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    if (!session || !savedModels.includes(testModel.value)) return;
    const state = session;
    const key = testKey.value.trim() || (generatedIsActive ? generated?.key : '');
    if (!key) {
      feedback('test-result', '请输入专用 CPA Key。', true);
      return;
    }
    testKey.value = '';
    sendButton.disabled = true;
    feedback('test-output', '');
    feedback('test-result', '正在验证专用 Key 和 BPS 模型…');
    try {
      const model = testModel.value;
      const signal = state.controller.signal;
      const catalog = await callerFetch('/v1/models', key, signal);
      if (!catalog.ok || !(await catalog.json()).data?.some((item) => item.id === model && item.owned_by === 'cpa-bps')) {
        throw new Error('专用 Key 或 BPS 模型不可用。请确认全局开关和账号已启用，再重试。');
      }
      feedback('test-result', '测试请求已发送，等待 BPS SSE…');
      await streamTest(key, model, byID('test-prompt').value, signal);
      if (session === state) feedback('test-result', '测试完成。');
    } catch (error) {
      if (session === state) feedback('test-result', `测试失败。${error instanceof TypeError ? '无法读取 CPA 响应。' : error.message}`, true);
    } finally {
      if (session === state) sendButton.disabled = false;
    }
  });

  return {open, reset};
}

async function waitForReload(key, revision, signal) {
  const until = AbortSignal.any([signal, AbortSignal.timeout(7000)]);
  while (!until.aborted) {
    try {
      const status = await managementGet('status', key, null, until);
      if (status.setup_revision === revision) return true;
    } catch (error) {
      if (error.message === 'access' || error.message === 'key') throw error;
    }
    if (!until.aborted) await new Promise((done) => setTimeout(done, 250));
  }
  return false;
}

function callerFetch(path, key, signal, body) {
  const headers = {Authorization: `Bearer ${key}`, Accept: body ? 'text/event-stream' : 'application/json'};
  if (body) headers['Content-Type'] = 'application/json';
  return fetch(path, {method: body ? 'POST' : 'GET', body: body ? JSON.stringify(body) : undefined,
    headers, signal, credentials: 'same-origin', redirect: 'manual', cache: 'no-store', referrerPolicy: 'no-referrer'});
}

async function streamTest(key, model, input, signal) {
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
          feedback('test-output', text);
        }
        if (event.error || ['error', 'response.failed', 'response.incomplete'].includes(event.type)) {
          const code = event.error?.code ?? event.code;
          throw new Error(typeof code === 'string' && /^[a-z0-9_]{1,80}$/i.test(code) ? `CPA 返回错误 ${code}。` : 'BPS 流返回错误。');
        }
        if (event.type === 'response.completed' && event.response?.status === 'completed') {
          if (!text) {
            const output = event.response.output?.flatMap((item) => item.type === 'message' ? item.content ?? [] : []) ?? [];
            const finalText = output.filter((part) => part.type === 'output_text').map((part) => part.text).join('');
            feedback('test-output', finalText.slice(0, 1 << 20));
          }
          return;
        }
      }
      if (pending.length > 2 << 20) throw new Error('CPA SSE 事件超过测试页大小限制。');
    }
  } finally {
    await reader.cancel().catch(() => {});
  }
}
