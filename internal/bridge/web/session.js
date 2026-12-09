// Panel storage contract from router-for-me/Cli-Proxy-API-Management-Center
// v1.29.5, src/stores/useAuthStore.ts and src/utils/encryption.ts (MIT).
export const authStorageKey = 'cli-proxy-auth';
export const signedInKey = 'isLoggedIn';
const encodedPrefix = 'enc::v2::';
const managementRoot = '/v0/management/plugins/cpa-codex-bps-bridge/';

export function rememberedKey(storage, location) {
  try {
    if (storage.getItem(signedInKey) !== 'true') return '';
    const stored = storage.getItem(authStorageKey);
    if (!stored?.startsWith(encodedPrefix)) return '';
    const encoded = atob(stored.slice(encodedPrefix.length));
    const salt = new TextEncoder().encode(`cli-proxy-api-webui::secure-storage|${location.host}`);
    const decoded = Uint8Array.from(encoded, (byte, index) => (
      byte.charCodeAt(0) ^ salt[index % salt.length]
    ));
    const {state} = JSON.parse(new TextDecoder('utf-8', {fatal: true}).decode(decoded));
    if (state?.rememberPassword !== true || typeof state.managementKey !== 'string' ||
        typeof state.apiBase !== 'string') return '';
    const url = new URL(state.apiBase);
    if (url.origin !== location.origin || url.pathname !== '/' ||
        url.username || url.password || url.search || url.hash) return '';
    return state.managementKey.trim();
  } catch {
    return '';
  }
}

export function managementGet(endpoint, key, query, signal) {
  return managementRequest(endpoint, key, query, signal);
}

export function managementPost(endpoint, key, body, signal) {
  return managementRequest(endpoint, key, null, signal, body, 'POST');
}

export function managementPatch(endpoint, key, body, signal) {
  return managementRequest(endpoint, key, null, signal, body, 'PATCH');
}

async function managementRequest(endpoint, key, query, signal, body, method = 'GET') {
  const url = managementRoot + endpoint + (query ? '?' + query : '');
  const headers = {Authorization: `Bearer ${key}`, Accept: 'application/json'};
  if (body) headers['Content-Type'] = 'application/json';
  const response = await fetch(url, {
    method,
    body: body ? JSON.stringify(body) : undefined,
    headers,
    credentials: 'same-origin',
    redirect: 'manual',
    cache: 'no-store',
    referrerPolicy: 'no-referrer',
    signal,
  });
  const type = response.headers.get('content-type') ?? '';
  const fromCPA = response.headers.has('x-cpa-version');
  if (response.type === 'opaqueredirect' || response.status >= 300 && response.status < 400 ||
      (type.includes('text/html') && !fromCPA) ||
      (!fromCPA && (response.status === 401 || response.status === 403))) {
    throw new Error('access');
  }
  if ((response.status === 401 || response.status === 403) && !type.includes('application/json')) throw new Error('key');
  if (response.status === 404 && !type.includes('application/json') || response.headers.get('x-cpa-support-plugin') === '0') {
    throw new Error('plugin');
  }
  if (!fromCPA || !type.includes('application/json')) throw new Error('unexpected_response');
  const result = await response.json();
  if (!response.ok) {
    const code = result?.error;
    if (typeof code === 'string' && /^(bps_[a-z_]+|codex_identity_[a-z_]+|host_auth_list_unavailable|too_many_pending_authorizations)$/.test(code)) {
      const error = new Error(code);
      error.detail = typeof result.detail === 'string' ? result.detail : '';
      throw error;
    }
    if (response.status === 401 || response.status === 403) throw new Error('key');
    if (response.status === 404) throw new Error('plugin');
    throw new Error('management');
  }
  return result;
}
