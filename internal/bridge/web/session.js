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

export async function managementGet(endpoint, key, query, signal) {
  const url = managementRoot + endpoint + (query ? '?' + query : '');
  const response = await fetch(url, {
    headers: {Authorization: `Bearer ${key}`, Accept: 'application/json'},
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
  if (response.status === 401 || response.status === 403) throw new Error('key');
  if (response.status === 404 || response.headers.get('x-cpa-support-plugin') === '0') {
    throw new Error('plugin');
  }
  if (!fromCPA || !type.includes('application/json')) throw new Error('unexpected_response');
  const body = await response.json();
  if (response.status === 503 && body?.error === 'host_auth_list_unavailable') {
    throw new Error('host_auth_list_unavailable');
  }
  if (!response.ok) throw new Error('management');
  return body;
}
