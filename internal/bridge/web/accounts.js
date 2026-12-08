import {managementGet, managementPost} from './session.js';

const el = (id) => document.getElementById(id);
const statusLabels = {active: '可用', disabled: '已停用', unavailable: '不可用', unknown: '未知'};
const bpsLabels = {
  unbound: '未授权', disabled: '已授权，未启用', enabled: '已启用',
  expired: '需重新授权', unavailable: '授权状态不可用', upstream_changed: '转发地址已变更，需重新授权',
};

function node(tag, value, className) {
  const element = document.createElement(tag);
  if (value != null) element.textContent = value;
  if (className) element.className = className;
  return element;
}

function button(label, run, hint) {
  const control = node('button', label);
  control.type = 'button';
  control.addEventListener('click', run);
  if (hint) control.title = hint;
  return control;
}

function badge(text, state) {
  const label = node('span', text, 'badge');
  label.dataset.state = state;
  return label;
}

function date(value) {
  if (!value) return '—';
  const instant = new Date(value);
  return Number.isNaN(instant.valueOf()) ? '—' : instant.toLocaleString();
}

function bytes(size) {
  if (!Number.isFinite(size) || size < 0) return '—';
  return size < 1024 ? `${size} B` : `${(size / 1024).toLocaleString(undefined, {maximumFractionDigits: 1})} KiB`;
}

function requestHistory(title, requests, detailed = false) {
  const section = node('section', null, 'request-history');
  const heading = node('div', null, 'request-heading');
  const counts = node('div', null, 'request-counts');
  counts.append(node('span', `成功 ${requests?.success ?? '—'}`, 'count-success'),
    node('span', `失败 ${requests?.failed ?? '—'}`, 'count-failed'));
  heading.append(node('strong', title), counts);
  section.append(heading);

  const recent = requests?.recent_requests ?? [];
  if (!recent.length) return section;
  const segments = node('div', null, 'request-segments');
  segments.setAttribute('aria-hidden', 'true');
  for (const bucket of recent) {
    const segment = node('span');
    segment.dataset.outcome = bucket.failed > 0 ? (bucket.success > 0 ? 'mixed' : 'failed') : (bucket.success > 0 ? 'ok' : 'idle');
    segment.title = `${bucket.time} · 成功 ${bucket.success} · 失败 ${bucket.failed}`;
    segments.append(segment);
  }
  section.append(segments);
  if (detailed) {
    const table = node('table', null, 'request-table');
    table.append(node('caption', '近期请求按时间段汇总'));
    const head = table.createTHead().insertRow();
    for (const label of ['时间段', '成功', '失败']) {
      const cell = node('th', label);
      cell.scope = 'col';
      head.append(cell);
    }
    const body = table.createTBody();
    for (const bucket of [...recent].reverse()) {
      const row = body.insertRow();
      row.insertCell().textContent = bucket.time;
      row.insertCell().textContent = bucket.success;
      row.insertCell().textContent = bucket.failed;
    }
    const expandable = node('details', null, 'request-breakdown');
    expandable.append(node('summary', '按时间段查看'), table);
    section.append(expandable);
  }
  return section;
}

export function accountCard(entry, data, actions) {
  const card = node('article', null, 'auth-card');
  const state = entry.bps?.state ?? 'unavailable';
  card.dataset.state = entry.status;
  const header = node('header', null, 'auth-card-head');
  header.append(badge('Codex', 'brand'), node('h3', entry.email || entry.name), badge(statusLabels[entry.status] ?? '未知', entry.status));
  card.append(header);
  if (entry.email && entry.email !== entry.name) card.append(node('p', entry.name, 'auth-filename'));
  card.append(requestHistory(entry.bps?.requests ? 'BPS 请求记录' : '原生 Codex 请求记录', entry.bps?.requests ?? entry.requests));
  const metadata = node('div', null, 'auth-metadata');
  metadata.append(node('span', bytes(entry.size)), node('span', date(entry.modified_at)));
  if (entry.bps?.priority != null) metadata.append(node('span', `优先级 ${entry.bps.priority}`));
  if (entry.bps?.weight != null) metadata.append(node('span', `权重 ${entry.bps.weight}`));
  card.append(metadata);

  const footer = node('footer', null, 'auth-card-footer');
  const binding = badge(`BPS · ${bpsLabels[state] ?? bpsLabels.unavailable}`, state);
  if (entry.bps?.expires_at) binding.title = `凭据有效期至 ${date(entry.bps.expires_at)}`;
  const controls = node('div', null, 'actions auth-actions');
  footer.append(binding, controls);
  card.append(footer);
  if (!entry.auth_index) return card;
  controls.append(button('详情', () => actions.details(entry)));
  if (entry.status !== 'disabled' && (data.bps_device_ready || data.bps_browser_ready)) {
    controls.append(button(state === 'unbound' ? '授权' : '重新授权', () => actions.authorize(entry, data),
      '为同一账号绑定 BPS 凭据。'));
  }
  if (state === 'enabled' || state === 'disabled' && entry.status === 'active') {
    const enabled = state === 'disabled';
    controls.append(button(enabled ? '启用' : '停用',
      () => void actions.change('toggle', {auth_index: entry.auth_index, enabled}, enabled ? '已启用 BPS 账号。' : '已停用 BPS 账号。'),
      '只影响 BPS 转发。'));
  }
  if (state !== 'unbound' && state !== 'unavailable') {
    controls.append(button('解绑', async () => {
      if (await actions.confirm('清除该账号的 BPS 授权？')) {
        await actions.change('unbind', {auth_index: entry.auth_index}, '已解绑 BPS 账号。');
      }
    }));
  }
  return card;
}

function renderFile(prefix, file, extra) {
  const fields = [
    ['文件名', file.name], ['状态', statusLabels[file.status] ?? '未知'], ['文件大小', bytes(file.size)],
    ['修改时间', date(file.modified_at)], ['创建时间', date(file.created_at)],
    ['最近刷新', date(file.last_refresh)], ['下次重试', date(file.next_retry_at)],
    ['优先级', file.priority ?? '默认 0'], ['权重', file.weight ?? '默认 1'],
    ...extra,
  ];
  el(`${prefix}-detail-fields`).replaceChildren(...fields.flatMap(([label, value]) => [node('dt', label), node('dd', value)]));
  el(`${prefix}-detail-requests`).replaceChildren(requestHistory('请求记录', file.requests, true));
}

export function accountDetails({failure, notify, onUpdate}) {
  const dialog = el('account-detail-dialog');
  const form = el('routing-form');
  const priority = el('credential-priority');
  const weight = el('credential-weight');
  let selected;
  let request;
  let savedValues;

  function showRouting(values) {
    priority.value = values.priority ?? '';
    weight.value = values.weight ?? '';
    savedValues = {priority: priority.value, weight: weight.value};
  }

  function close() {
    request?.abort();
    selected = undefined;
    if (dialog.open) dialog.close();
  }

  async function open(entry, key) {
    close();
    request = new AbortController();
    const {signal} = request;
    selected = {index: entry.auth_index, key};
    el('account-detail-name').textContent = entry.name;
    el('account-detail-content').hidden = true;
    el('account-detail-loading').hidden = false;
    dialog.showModal();
    try {
      const data = await managementGet('accounts/detail', key, new URLSearchParams({auth_index: entry.auth_index}), signal);
      if (signal.aborted) return;
      renderFile('native', data.native, [['账号', data.email ?? '—'], ['类型', data.account_type ?? '—']]);
      el('bps-detail-section').hidden = !data.bps;
      if (data.bps) {
        renderFile('bps', data.bps, [['授权有效期', date(data.expires_at)], ['目录更新时间', date(data.catalog_updated_at)]]);
        showRouting(data.bps);
      }
      el('account-detail-content').hidden = false;
    } catch (error) {
      if (!signal.aborted) failure(error);
    } finally {
      if (!signal.aborted) el('account-detail-loading').hidden = true;
    }
  }

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (!selected) return;
    const patch = {auth_index: selected.index};
    for (const [field, input, maximum] of [['priority', priority, Number.MAX_SAFE_INTEGER], ['weight', weight, 1_000_000]]) {
      const text = input.value.trim();
      if (text === savedValues[field]) continue;
      const value = Number(text);
      if (text && (!/^[+-]?\d+$/.test(text) || !Number.isSafeInteger(value) || value > maximum)) {
        notify(field === 'weight' ? '权重须为不超过 1,000,000 的整数。' : '请输入有效的整数优先级。', true);
        input.focus();
        return;
      }
      patch[field] = text ? value : null;
    }
    if (Object.keys(patch).length === 1) return;
    const {signal} = request;
    const submit = event.submitter;
    submit.disabled = priority.disabled = weight.disabled = true;
    try {
      const saved = await managementPost('accounts/routing', selected.key, patch, signal);
      if (signal.aborted) return;
      showRouting(saved);
      const fields = el('bps-detail-fields');
      for (const [label, value] of [['优先级', saved.priority ?? '默认 0'], ['权重', saved.weight ?? '默认 1']]) {
        const term = [...fields.querySelectorAll('dt')].find((element) => element.textContent === label);
        if (term) term.nextElementSibling.textContent = value;
      }
      notify('已保存 BPS 调度配置。');
      await onUpdate();
    } catch (error) {
      if (!signal.aborted) failure(error);
    } finally {
      submit.disabled = priority.disabled = weight.disabled = false;
    }
  });
  el('close-account-detail').addEventListener('click', close);
  dialog.addEventListener('cancel', (event) => {
    event.preventDefault();
    close();
  });
  return {open, close};
}
